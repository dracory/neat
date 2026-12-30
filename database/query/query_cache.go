package query

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	contractsdb "github.com/dracory/neat/contracts/database"
	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/database/cache"
	neatdb "github.com/dracory/neat/database/db"
)

const defaultQueryCacheTTL = 5 * time.Minute

var cacheSelectTokenPattern = regexp.MustCompile(`(?i)\bselect\b`)
var cacheUnionTokenPattern = regexp.MustCompile(`(?i)\bunion\b`)

func init() {
	gob.Register(map[string]any{})
	gob.Register([]any{})
	gob.Register([]string{})
	gob.Register([]int{})
	gob.Register([]int64{})
	gob.Register([]byte{})
	gob.Register(time.Time{})
}

type cachedQueryResult struct {
	DestinationType     string
	LookupNamespace     string
	Data                []byte
	EmptyValueWasNonNil bool
}

var errCacheLookupMismatch = errors.New("cached result belongs to another lookup namespace")

type cacheWriteTracker struct {
	mu      sync.Mutex
	pending map[*sql.Tx]map[string]struct{}
}

func newCacheWriteTracker() *cacheWriteTracker {
	return &cacheWriteTracker{pending: make(map[*sql.Tx]map[string]struct{})}
}

func (t *cacheWriteTracker) add(tx *sql.Tx, table string) {
	if tx == nil || table == "" {
		return
	}
	t.mu.Lock()
	if t.pending[tx] == nil {
		t.pending[tx] = make(map[string]struct{})
	}
	t.pending[tx][table] = struct{}{}
	t.mu.Unlock()
}

func (t *cacheWriteTracker) tables(tx *sql.Tx) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	tables := make([]string, 0, len(t.pending[tx]))
	for table := range t.pending[tx] {
		tables = append(tables, table)
	}
	delete(t.pending, tx)
	return tables
}

func (t *cacheWriteTracker) clear(tx *sql.Tx) {
	t.mu.Lock()
	delete(t.pending, tx)
	t.mu.Unlock()
}

// Cache enables result caching for the next terminal read operation.
//
// Supported forms are Cache(), Cache(ttl), Cache(key), and Cache(key, ttl).
// Generated keys include the SQL, arguments, destination type, lookup namespace,
// and physical database identity. Custom keys share the physical invalidation
// namespace so CacheInvalidate can remove them across credential rotations.
func (q *Query) Cache(args ...any) orm.Query {
	q.cacheEnabled = true
	q.cacheKey = ""
	q.cacheTTL = q.cacheDefaultTTL

	switch len(args) {
	case 0:
		return q
	case 1:
		switch v := args[0].(type) {
		case time.Duration:
			if v < 0 {
				q.buildError = fmt.Errorf("cache ttl cannot be negative")
				return q
			}
			q.cacheTTL = v
		case string:
			if v == "" {
				q.buildError = fmt.Errorf("cache key cannot be empty")
				return q
			}
			q.cacheKey = v
		default:
			q.buildError = fmt.Errorf("cache argument must be a duration or key string, got %T", args[0])
		}
		return q
	case 2:
		key, keyOK := args[0].(string)
		ttl, ttlOK := args[1].(time.Duration)
		if !keyOK || !ttlOK {
			q.buildError = fmt.Errorf("cache arguments must be (key string, ttl time.Duration)")
			return q
		}
		if key == "" {
			q.buildError = fmt.Errorf("cache key cannot be empty")
			return q
		}
		if ttl < 0 {
			q.buildError = fmt.Errorf("cache ttl cannot be negative")
			return q
		}
		q.cacheKey = key
		q.cacheTTL = ttl
		return q
	default:
		q.buildError = fmt.Errorf("cache accepts at most a key and ttl")
		return q
	}
}

// CacheTags adds tags to the next cached read. Tags can be invalidated as a
// group with CacheInvalidateTags. The primary table is always tagged
// automatically as "table:<table>".
func (q *Query) CacheTags(tags ...string) orm.Query {
	for _, tag := range tags {
		if tag != "" {
			q.cacheTags = append(q.cacheTags, tag)
		}
	}
	return q
}

// CacheInvalidate removes custom-keyed cache entries for this connection.
func (q *Query) CacheInvalidate(keys ...string) error {
	backend := q.cacheBackend
	if backend == nil {
		return nil
	}
	for _, key := range keys {
		if key == "" {
			continue
		}
		if err := backend.Delete(q.cacheContext(), q.namespacedCustomCacheKey(key)); err != nil {
			return err
		}
	}
	return nil
}

// CacheInvalidateTags invalidates all cache entries carrying any of the tags.
func (q *Query) CacheInvalidateTags(tags ...string) error {
	backend := q.cacheBackend
	if backend == nil {
		return nil
	}
	namespaced := make([]string, 0, len(tags))
	for _, tag := range tags {
		if tag != "" {
			namespaced = append(namespaced, q.namespacedCacheTag(tag))
		}
	}
	if len(namespaced) == 0 {
		return nil
	}
	return backend.InvalidateTags(q.cacheContext(), namespaced...)
}

// UseCacheBackend configures the backend shared by clones of this query. A
// zero default TTL means Cache() entries do not expire unless a TTL is passed.
func (q *Query) UseCacheBackend(backend cache.Backend, defaultTTL ...time.Duration) {
	q.cacheBackend = backend
	if len(defaultTTL) > 0 {
		q.cacheDefaultTTL = defaultTTL[0]
	}
}

// CacheBackend returns the backend shared by clones of this query.
func (q *Query) CacheBackend() cache.Backend {
	return q.cacheBackend
}

// CacheDefaultTTL returns the TTL used by Cache() when no explicit TTL is given.
func (q *Query) CacheDefaultTTL() time.Duration {
	return q.cacheDefaultTTL
}

// UseCacheNamespace sets the logical database namespace used in cache keys.
// Applications sharing one backend across processes should use the same stable
// namespace for the same physical database and different namespaces for
// different databases.
func (q *Query) UseCacheNamespace(namespace string) {
	q.cacheNamespaceOverride = namespace
}

// UseConfiguredCacheNamespace records the configured fallback namespace without
// overriding a stronger physical identity.
func (q *Query) UseConfiguredCacheNamespace(namespace string) {
	q.cacheConfiguredNamespace = namespace
}

// CacheNamespaceOverride returns the explicitly configured namespace, if any.
func (q *Query) CacheNamespaceOverride() string {
	return q.cacheNamespaceOverride
}

// UsesMemoryCacheStorage reports whether this connection uses volatile SQLite-style memory storage.
func (q *Query) UsesMemoryCacheStorage() bool {
	return q.cacheMemoryStorage
}

func newCacheInstanceNamespace() string {
	var randomness [16]byte
	if _, err := rand.Read(randomness[:]); err == nil {
		return "instance:" + hex.EncodeToString(randomness[:])
	}
	return fmt.Sprintf("instance:%d", time.Now().UnixNano())
}

var cacheProcessNamespace = newCacheInstanceNamespace()

func sqliteCacheStoragePath(path string) string {
	path = strings.TrimSpace(path)
	if strings.HasPrefix(path, "file:") {
		if parsed, err := url.Parse(path); err == nil {
			switch {
			case parsed.Path != "":
				// url.Parse decodes URI paths once; decode no further here.
				path = parsed.Path
			case parsed.Opaque != "":
				if decoded, err := url.PathUnescape(parsed.Opaque); err == nil {
					path = decoded
				} else {
					path = parsed.Opaque
				}
			}
			if parsed.Host != "" && parsed.Host != "localhost" {
				path = "//" + parsed.Host + path
			}
		} else {
			path = strings.TrimPrefix(path, "file:")
		}
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if absolute, err := filepath.Abs(path); err == nil {
		return absolute
	}
	return filepath.Clean(path)
}

func splitCachePathIdentity(identity string) (path string, options string) {
	parts := strings.SplitN(identity, "?", 2)
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return identity, ""
}

func sqliteCacheMemoryPath(path string) string {
	if !strings.HasPrefix(path, "file:") {
		return path
	}
	if parsed, err := url.Parse(path); err == nil {
		switch {
		case parsed.Path != "":
			return parsed.Path
		case parsed.Opaque != "":
			if decoded, err := url.PathUnescape(parsed.Opaque); err == nil {
				return decoded
			}
			return parsed.Opaque
		}
	}
	path = strings.TrimPrefix(path, "file:")
	if decoded, err := url.PathUnescape(path); err == nil {
		return decoded
	}
	return path
}

func sqliteCacheOption(options url.Values, key string) string {
	for optionKey, values := range options {
		if strings.EqualFold(optionKey, key) && len(values) > 0 {
			return values[0]
		}
	}
	return ""
}

func sqliteMemoryCacheIdentity(identity string) (name string, memory bool, shared bool) {
	path, rawOptions := splitCachePathIdentity(identity)
	options, _ := url.ParseQuery(rawOptions)
	name = sqliteCacheMemoryPath(path)
	memory = sqliteCacheOption(options, "mode") == "memory" || name == ":memory:"
	shared = sqliteCacheOption(options, "cache") == "shared"
	return name, memory, shared
}

func sqliteSharedMemoryCacheIdentity(identity string) bool {
	_, memory, shared := sqliteMemoryCacheIdentity(identity)
	return memory && shared
}

func sqliteCacheConnectionIdentity(conn neatdb.ConnectionConfig, builtDSN string) (string, bool) {
	if conn.Driver != contractsdb.DriverSqlite && conn.Driver != contractsdb.DriverTurso {
		return "", false
	}
	identity := conn.Dsn
	if identity == "" {
		identity = builtDSN
	}
	if identity == "" {
		identity = conn.Database
	}
	return identity, true
}

func connectionUsesSharedMemoryCache(conn neatdb.ConnectionConfig, builtDSN string) bool {
	identity, supported := sqliteCacheConnectionIdentity(conn, builtDSN)
	return supported && sqliteSharedMemoryCacheIdentity(identity)
}

func connectionUsesMemoryCache(conn neatdb.ConnectionConfig, builtDSN string) bool {
	identity, supported := sqliteCacheConnectionIdentity(conn, builtDSN)
	if !supported {
		return false
	}
	_, memory, _ := sqliteMemoryCacheIdentity(identity)
	return memory
}

func scopedSharedMemoryCacheNamespace(base string, conn neatdb.ConnectionConfig, builtDSN string) string {
	identity, _ := sqliteCacheConnectionIdentity(conn, builtDSN)
	name, _, _ := sqliteMemoryCacheIdentity(identity)
	memoryIdentity := strings.Join([]string{string(conn.Driver), cacheProcessNamespace, name}, "\x00")
	return "shared-memory:" + cacheNamespaceID(base) + ":" + cacheNamespaceID(memoryIdentity)
}

func parseNativeMySQLCacheDSN(dsn string) (neatdb.ConnectionConfig, bool) {
	config := neatdb.ConnectionConfig{Driver: contractsdb.DriverMysql, Dsn: dsn}
	slash := strings.LastIndex(dsn, "/")
	if slash < 0 {
		return config, false
	}
	authority := dsn[:slash]
	databaseAndQuery := dsn[slash+1:]
	databaseName := databaseAndQuery
	if question := strings.IndexByte(databaseName, '?'); question >= 0 {
		databaseName = databaseName[:question]
	}
	if decoded, err := url.PathUnescape(databaseName); err == nil {
		databaseName = decoded
	}
	if databaseName == "" {
		return config, false
	}
	config.Database = databaseName

	hostPart := authority
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		userPass := authority[:at]
		hostPart = authority[at+1:]
		if colon := strings.IndexByte(userPass, ':'); colon >= 0 {
			config.Username = userPass[:colon]
			config.Password = userPass[colon+1:]
		} else {
			config.Username = userPass
		}
	}

	network := hostPart
	address := ""
	hasAddress := false
	if open := strings.IndexByte(hostPart, '('); open >= 0 {
		if !strings.HasSuffix(hostPart, ")") {
			return config, false
		}
		network = hostPart[:open]
		address = hostPart[open+1 : len(hostPart)-1]
		hasAddress = true
	}
	if network == "" {
		network = "tcp"
	}

	switch network {
	case "tcp":
		if !hasAddress || address == "" {
			config.Host = "127.0.0.1"
			config.Port = 3306
		} else {
			host, portText, err := net.SplitHostPort(address)
			if err != nil {
				host = strings.TrimPrefix(strings.TrimSuffix(address, "]"), "[")
				portText = "3306"
			}
			port, err := strconv.Atoi(portText)
			if err != nil {
				return config, false
			}
			config.Host = host
			config.Port = port
		}
	case "unix":
		if !hasAddress || address == "" {
			address = "/tmp/mysql.sock"
		}
		config.Host = "\x00unix\x00" + address
	default:
		if !hasAddress || address == "" {
			return config, false
		}
		config.Host = "\x00" + network + "\x00" + address
	}

	if question := strings.IndexByte(databaseAndQuery, '?'); question >= 0 {
		if values, err := url.ParseQuery(databaseAndQuery[question+1:]); err == nil {
			config.Loc = values.Get("loc")
			config.Charset = values.Get("charset")
		}
	}
	return config, true
}

func cacheConnectionConfig(conn neatdb.ConnectionConfig) neatdb.ConnectionConfig {
	if conn.Dsn == "" {
		return conn
	}
	if conn.Driver == contractsdb.DriverMysql {
		if parsed, ok := parseNativeMySQLCacheDSN(conn.Dsn); ok {
			return parsed
		}
	}
	parsed, err := neatdb.ParseDSN(conn.Dsn)
	if err != nil || parsed.Driver != conn.Driver {
		return conn
	}
	if parsed.Host == "" && parsed.Database == "" {
		return conn
	}
	return parsed
}

func tursoCacheEndpoint(identity string) string {
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return ""
	}
	path, _ := splitCachePathIdentity(identity)
	if strings.HasPrefix(path, "file:") {
		return "file\x00" + sqliteCacheStoragePath(path)
	}
	if parsed, err := url.Parse(identity); err == nil && parsed.Hostname() != "" {
		host := strings.ToLower(parsed.Hostname())
		port := parsed.Port()
		scheme := parsed.Scheme
		if scheme == "libsql" {
			if parsed.Query().Get("tls") == "0" {
				scheme = "http"
			} else {
				scheme = "https"
			}
		}
		if port == "" {
			switch scheme {
			case "https", "wss":
				port = "443"
			case "http", "ws":
				port = "80"
			}
		}
		transport := "plain"
		if scheme == "https" || scheme == "wss" {
			transport = "tls"
		}
		endpoint := transport + "://" + host
		if port != "" {
			endpoint = transport + "://" + net.JoinHostPort(host, port)
		}
		if parsed.EscapedPath() != "" && parsed.EscapedPath() != "/" {
			endpoint += parsed.EscapedPath()
		}
		return endpoint
	}
	return strings.TrimPrefix(strings.TrimPrefix(path, "turso://"), "libsql://")
}

// stableConnectionCacheIdentity returns the physical database identity used
// for invalidation dependencies and the credential/settings identity used only
// for result lookup. Keeping them separate lets credential rotation or
// representation settings split cached representations without splitting write
// invalidation for the same underlying database.
func stableConnectionCacheIdentity(conn neatdb.ConnectionConfig, builtDSN string) (storage string, lookup string) {
	switch conn.Driver {
	case contractsdb.DriverSqlite:
		identity := conn.Dsn
		if identity == "" {
			identity = builtDSN
		}
		if identity == "" {
			identity = conn.Database
		}
		path, options := splitCachePathIdentity(identity)
		_, memory, _ := sqliteMemoryCacheIdentity(identity)
		if path == "" || memory {
			return "", ""
		}
		return string(conn.Driver) + "\x00" + sqliteCacheStoragePath(path), options
	case contractsdb.DriverTurso:
		identity := conn.Dsn
		if identity == "" {
			identity = builtDSN
		}
		if identity == "" {
			identity = conn.Database
		}
		endpoint := tursoCacheEndpoint(identity)
		_, memory, _ := sqliteMemoryCacheIdentity(identity)
		if endpoint == "" || memory {
			return "", ""
		}
		_, options := splitCachePathIdentity(identity)
		lookupParts := []string{options, conn.Username, conn.Password}
		return string(conn.Driver) + "\x00" + endpoint, strings.Join(lookupParts, "\x00")
	case contractsdb.DriverMysql, contractsdb.DriverPostgres, contractsdb.DriverSqlserver, contractsdb.DriverOracle:
		identity := cacheConnectionConfig(conn)
		if identity.Host == "" || identity.Database == "" {
			return "", ""
		}
		if identity.Port == 0 {
			switch conn.Driver {
			case contractsdb.DriverMysql:
				identity.Port = 3306
			case contractsdb.DriverPostgres:
				identity.Port = 5432
			case contractsdb.DriverSqlserver:
				identity.Port = 1433
			case contractsdb.DriverOracle:
				identity.Port = 1521
			}
		}
		hostIdentity := strings.ToLower(identity.Host)
		if strings.Contains(identity.Host, "\x00") || strings.HasPrefix(identity.Host, "/") || strings.HasPrefix(identity.Host, "unix:") {
			hostIdentity = identity.Host
		}
		storageParts := []string{
			string(conn.Driver),
			hostIdentity,
			fmt.Sprintf("%d", identity.Port),
			identity.Database,
			identity.Schema,
		}
		effectiveDSN := conn.Dsn
		if effectiveDSN == "" {
			effectiveDSN = builtDSN
		}
		lookupParts := []string{
			effectiveDSN,
			identity.Username,
			identity.Password,
			identity.Loc,
			identity.Timezone,
			identity.Charset,
		}
		return strings.Join(storageParts, "\x00"), strings.Join(lookupParts, "\x00")
	default:
		// In-process, file-backed, and opaque connection-string drivers cannot be
		// distinguished reliably from their configuration, so they keep isolated
		// per-instance namespaces.
		return "", ""
	}
}

// UseStableCacheNamespace sets the namespace derived from a physical connection identity when one can be determined.
func (q *Query) UseStableCacheNamespace(conn neatdb.ConnectionConfig, builtDSN string) bool {
	q.cacheSharedMemory = connectionUsesSharedMemoryCache(conn, builtDSN)
	q.cacheMemoryStorage = connectionUsesMemoryCache(conn, builtDSN)
	storage, lookup := stableConnectionCacheIdentity(conn, builtDSN)
	if storage == "" {
		if q.cacheSharedMemory && q.cacheConfiguredNamespace != "" {
			q.UseCacheNamespace(scopedSharedMemoryCacheNamespace(q.cacheConfiguredNamespace, conn, builtDSN))
		}
		return false
	}
	q.cacheNamespaceValue = storage
	q.cacheLookupIdentity = lookup
	return true
}

// DisableQueryCache prevents terminal reads from using the cache. It is used
// for routed read/write configurations whose cache relationship cannot be
// inferred safely.
func (q *Query) DisableQueryCache() {
	q.cacheDisabled = true
}

func (q *Query) cacheContext() context.Context {
	if q.ctx != nil {
		return q.ctx
	}
	return context.Background()
}

func (q *Query) cacheDependencyNamespace() string {
	if q.cacheNamespaceOverride != "" {
		return "override\x00" + q.cacheNamespaceOverride
	}
	if q.cacheNamespaceValue != "" {
		return q.cacheNamespaceValue
	}
	return newCacheInstanceNamespace()
}

func (q *Query) cacheLookupNamespace() string {
	namespace := q.cacheDependencyNamespace()
	if q.cacheLookupIdentity != "" {
		namespace += "\x00lookup\x00" + q.cacheLookupIdentity
	}
	return namespace
}

func (q *Query) cacheLookupFingerprint() string {
	return cacheNamespaceID(q.cacheLookupNamespace())
}

func cacheNamespaceID(namespace string) string {
	sum := sha256.Sum256([]byte(namespace))
	return hex.EncodeToString(sum[:])
}

// Custom keys use the dependency namespace so CacheInvalidate can remove them
// across credential rotations. The cached payload still carries its lookup
// fingerprint and is rejected when a different role or representation reads it.
func (q *Query) namespacedCustomCacheKey(key string) string {
	return "neat:cache:" + cacheNamespaceID(q.cacheDependencyNamespace()) + ":key:" + key
}

func (q *Query) namespacedCacheTag(tag string) string {
	return "neat:cache:" + cacheNamespaceID(q.cacheDependencyNamespace()) + ":tag:" + tag
}

func (q *Query) cacheTableTags() ([]string, bool) {
	tags := make([]string, 0, len(q.joins)+1)
	table := cacheTableName(q.table)
	if table == "" || !isTableIdentifier(table) {
		return nil, false
	}
	tags = append(tags, q.namespacedCacheTag("table:"+table))
	for _, join := range q.joins {
		table := cacheTableName(join.query)
		if table == "" || !isTableIdentifier(table) {
			return nil, false
		}
		tags = append(tags, q.namespacedCacheTag("table:"+table))
	}
	return tags, true
}

func cacheSQLHasTrackableTables(sqlText string) bool {
	return len(cacheSelectTokenPattern.FindAllStringIndex(sqlText, -1)) == 1 && !cacheUnionTokenPattern.MatchString(sqlText)
}

func cacheTableName(table string) string {
	table = strings.TrimSpace(table)
	if table == "" {
		return ""
	}
	table = strings.Fields(table)[0]
	table = strings.Trim(table, "`\"")
	table = strings.TrimPrefix(table, "[")
	table = strings.TrimSuffix(table, "]")
	return strings.ToLower(table)
}

func (q *Query) generatedCacheKey(sqlText string, args []any, dest any) string {
	var material bytes.Buffer
	material.WriteString(q.cacheLookupNamespace())
	material.WriteByte(0)
	material.WriteString(sqlText)
	material.WriteByte(0)
	material.WriteString(cacheTypeKey(reflect.TypeOf(dest)))
	for _, arg := range args {
		material.WriteByte(0)
		_, _ = fmt.Fprintf(&material, "%T:%#v", arg, arg)
	}
	sum := sha256.Sum256(material.Bytes())
	return "neat:cache:generated:" + hex.EncodeToString(sum[:])
}

func (q *Query) readCacheKey(sqlText string, args []any, dest any) string {
	if q.cacheKey != "" {
		return q.namespacedCustomCacheKey(q.cacheKey)
	}
	return q.generatedCacheKey(sqlText, args, dest)
}

func (q *Query) canUseCache() bool {
	if !q.cacheEnabled || q.cacheDisabled || q.cacheBackend == nil || q.tx != nil || q.lockForUpdate || q.sharedLock {
		return false
	}
	if q.cacheSharedMemory && q.cacheNamespaceOverride == "" {
		return false
	}
	return len(q.withRelations) == 0 && len(q.withCountQueries) == 0 && len(q.withExistsQueries) == 0
}

// cacheDestinationReplaySafe reports whether a cached result can reproduce the
// normal scan exactly. Non-zero structs and non-empty slices/maps can contain
// caller-supplied state, so those requests fall back to the database instead
// of caching or serving a potentially contaminated snapshot. Scalars are safe
// because aggregate scans overwrite them completely.
func cacheDestinationReplaySafe(dest any) bool {
	v := reflect.ValueOf(dest)
	if !v.IsValid() || v.Kind() != reflect.Pointer || v.IsNil() {
		return false
	}
	v = v.Elem()
	switch v.Kind() {
	case reflect.Slice, reflect.Map:
		return v.Len() == 0
	case reflect.Struct:
		return v.IsZero()
	case reflect.Interface:
		return v.IsNil()
	default:
		return true
	}
}

func (q *Query) cacheEntryTags(sqlText string) ([]string, bool) {
	tableTags, tablesKnown := q.cacheTableTags()
	if !tablesKnown || !cacheSQLHasTrackableTables(sqlText) {
		return nil, false
	}
	tags := make([]string, 0, len(q.cacheTags)+len(tableTags))
	tags = append(tags, tableTags...)
	for _, tag := range q.cacheTags {
		tags = append(tags, q.namespacedCacheTag(tag))
	}
	return tags, true
}

func (q *Query) prepareCachePublication(sqlText string) {
	q.cacheGenerations = nil
	q.cacheGenerationCapture = false
	tags, trackable := q.cacheEntryTags(sqlText)
	if !trackable {
		return
	}
	dependencyTags := append([]string{cache.GlobalGenerationTag}, tags...)
	generations, err := q.cacheBackend.Generations(q.cacheContext(), dependencyTags...)
	if err != nil {
		q.logCacheWarning("query cache generation read failed: %v", err)
		return
	}
	q.cacheGenerations = generations
	q.cacheGenerationCapture = true
}

func (q *Query) loadCachedResult(sqlText string, args []any, dest any) bool {
	q.cacheReplaySafe = q.canUseCache() && cacheDestinationReplaySafe(dest)
	q.cacheGenerationCapture = false
	q.cacheGenerations = nil
	if !q.cacheReplaySafe {
		return false
	}
	key := q.readCacheKey(sqlText, args, dest)
	payload, found, err := q.cacheBackend.Get(q.cacheContext(), key)
	if err != nil {
		q.logCacheWarning("query cache read failed: %v", err)
		return false
	}
	if !found {
		q.prepareCachePublication(sqlText)
		return false
	}
	if err := decodeCachedQueryResult(payload, dest, q.cacheLookupFingerprint()); err != nil {
		if errors.Is(err, errCacheLookupMismatch) {
			q.prepareCachePublication(sqlText)
			return false
		}
		q.logCacheWarning("discarding unusable query cache entry: %v", err)
		if deleteErr := q.cacheBackend.Delete(q.cacheContext(), key); deleteErr != nil {
			q.logCacheWarning("query cache delete failed: %v", deleteErr)
		}
		q.prepareCachePublication(sqlText)
		return false
	}
	return true
}

func (q *Query) storeCachedResult(sqlText string, args []any, dest any) {
	if !q.canUseCache() || !q.cacheReplaySafe {
		return
	}
	payload, err := encodeCachedQueryResult(dest, q.cacheLookupFingerprint())
	if err != nil {
		q.logCacheWarning("query result could not be cached: %v", err)
		return
	}
	tags, trackable := q.cacheEntryTags(sqlText)
	if !trackable {
		return
	}
	key := q.readCacheKey(sqlText, args, dest)
	if !q.cacheGenerationCapture {
		return
	}
	if _, err := q.cacheBackend.SetIfGenerations(q.cacheContext(), key, payload, q.cacheTTL, tags, q.cacheGenerations); err != nil {
		q.logCacheWarning("query cache write failed: %v", err)
	}
}

func encodeCachedQueryResult(dest any, lookupNamespace string) ([]byte, error) {
	var data bytes.Buffer
	if err := gob.NewEncoder(&data).Encode(dest); err != nil {
		return nil, err
	}
	payload := cachedQueryResult{
		DestinationType:     cacheTypeKey(reflect.TypeOf(dest)),
		LookupNamespace:     lookupNamespace,
		Data:                data.Bytes(),
		EmptyValueWasNonNil: cacheDestinationWasNonNilEmpty(dest),
	}
	var encoded bytes.Buffer
	if err := gob.NewEncoder(&encoded).Encode(payload); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}

func decodeCachedQueryResult(encoded []byte, dest any, lookupNamespace string) error {
	var payload cachedQueryResult
	if err := gob.NewDecoder(bytes.NewReader(encoded)).Decode(&payload); err != nil {
		return err
	}
	if payload.LookupNamespace != lookupNamespace {
		return errCacheLookupMismatch
	}
	actual := cacheTypeKey(reflect.TypeOf(dest))
	if payload.DestinationType != actual {
		return fmt.Errorf("cached destination type %s does not match %s", payload.DestinationType, actual)
	}
	if err := gob.NewDecoder(bytes.NewReader(payload.Data)).Decode(dest); err != nil {
		return err
	}
	if payload.EmptyValueWasNonNil {
		restoreNonNilEmptyDestination(dest)
	}
	return nil
}

func cacheDestinationWasNonNilEmpty(dest any) bool {
	v := reflect.ValueOf(dest)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return false
	}
	v = v.Elem()
	return (v.Kind() == reflect.Slice || v.Kind() == reflect.Map) && !v.IsNil() && v.Len() == 0
}

func restoreNonNilEmptyDestination(dest any) {
	v := reflect.ValueOf(dest)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return
	}
	v = v.Elem()
	switch v.Kind() {
	case reflect.Slice:
		if v.IsNil() {
			v.Set(reflect.MakeSlice(v.Type(), 0, 0))
		}
	case reflect.Map:
		if v.IsNil() {
			v.Set(reflect.MakeMap(v.Type()))
		}
	}
}

func cacheTypeKey(t reflect.Type) string {
	if t == nil {
		return "<nil>"
	}
	if t.Name() != "" {
		pkg := t.PkgPath()
		if pkg == "" {
			return t.Name()
		}
		return pkg + "." + t.Name()
	}
	switch t.Kind() {
	case reflect.Pointer:
		return "*" + cacheTypeKey(t.Elem())
	case reflect.Slice:
		return "[]" + cacheTypeKey(t.Elem())
	case reflect.Array:
		return fmt.Sprintf("[%d]%s", t.Len(), cacheTypeKey(t.Elem()))
	case reflect.Map:
		return "map[" + cacheTypeKey(t.Key()) + "]" + cacheTypeKey(t.Elem())
	case reflect.Interface:
		return t.Kind().String()
	default:
		return t.Kind().String()
	}
}

func (q *Query) recordCacheWrite() {
	if q.cacheBackend == nil {
		return
	}
	table := cacheTableName(q.table)
	if table == "" {
		return
	}
	if q.tx != nil && q.cacheWrites != nil {
		q.cacheWrites.add(q.tx, table)
		return
	}
	q.invalidateCacheTable(table)
}

func (q *Query) invalidateCacheTable(table string) {
	if q.cacheBackend == nil || table == "" {
		return
	}
	if err := q.cacheBackend.InvalidateTags(q.cacheContext(), q.namespacedCacheTag("table:"+table)); err != nil {
		q.logCacheWarning("query cache invalidation failed: %v", err)
	}
}

func (q *Query) commitCacheWrites(tx *sql.Tx) {
	if q.cacheWrites == nil {
		return
	}
	for _, table := range q.cacheWrites.tables(tx) {
		q.invalidateCacheTable(table)
	}
}

func (q *Query) rollbackCacheWrites(tx *sql.Tx) {
	if q.cacheWrites != nil {
		q.cacheWrites.clear(tx)
	}
}

func (q *Query) logCacheWarning(format string, args ...any) {
	if q.log != nil {
		q.log.Warningf(format, args...)
	}
}
