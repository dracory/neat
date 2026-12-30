package query

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/database/cache"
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
	Data                []byte
	EmptyValueWasNonNil bool
}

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
// Generated keys include the SQL, arguments, destination type, connection, and
// database name. Custom keys are namespaced to the current connection.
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
		if err := backend.Delete(q.cacheContext(), q.namespacedCacheKey(key)); err != nil {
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

func (q *Query) cacheContext() context.Context {
	if q.ctx != nil {
		return q.ctx
	}
	return context.Background()
}

func (q *Query) cacheNamespace() string {
	databaseName := ""
	if q.dbConfig != nil {
		if conn, ok := q.dbConfig.Connections[q.connection]; ok {
			databaseName = conn.Database
		}
	}
	return q.connection + "\x00" + databaseName
}

func (q *Query) cacheNamespaceID() string {
	sum := sha256.Sum256([]byte(q.cacheNamespace()))
	return hex.EncodeToString(sum[:8])
}

func (q *Query) namespacedCacheKey(key string) string {
	return "neat:cache:" + q.cacheNamespaceID() + ":key:" + key
}

func (q *Query) namespacedCacheTag(tag string) string {
	return "neat:cache:" + q.cacheNamespaceID() + ":tag:" + tag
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
	material.WriteString(q.cacheNamespace())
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
		return q.namespacedCacheKey(q.cacheKey)
	}
	return q.generatedCacheKey(sqlText, args, dest)
}

func (q *Query) canUseCache() bool {
	return q.cacheEnabled && q.cacheBackend != nil && q.tx == nil && !q.lockForUpdate && !q.sharedLock
}

func (q *Query) loadCachedResult(sqlText string, args []any, dest any) bool {
	if !q.canUseCache() {
		return false
	}
	key := q.readCacheKey(sqlText, args, dest)
	payload, found, err := q.cacheBackend.Get(q.cacheContext(), key)
	if err != nil {
		q.logCacheWarning("query cache read failed: %v", err)
		return false
	}
	if !found {
		return false
	}
	if err := decodeCachedQueryResult(payload, dest); err != nil {
		q.logCacheWarning("discarding unusable query cache entry: %v", err)
		if deleteErr := q.cacheBackend.Delete(q.cacheContext(), key); deleteErr != nil {
			q.logCacheWarning("query cache delete failed: %v", deleteErr)
		}
		return false
	}
	return true
}

func (q *Query) storeCachedResult(sqlText string, args []any, dest any) {
	if !q.canUseCache() || len(q.withRelations) > 0 || len(q.withCountQueries) > 0 || len(q.withExistsQueries) > 0 {
		return
	}
	payload, err := encodeCachedQueryResult(dest)
	if err != nil {
		q.logCacheWarning("query result could not be cached: %v", err)
		return
	}
	tableTags, tablesKnown := q.cacheTableTags()
	if !tablesKnown || !cacheSQLHasTrackableTables(sqlText) {
		return
	}
	tags := make([]string, 0, len(q.cacheTags)+len(tableTags))
	tags = append(tags, tableTags...)
	for _, tag := range q.cacheTags {
		tags = append(tags, q.namespacedCacheTag(tag))
	}
	if err := q.cacheBackend.Set(q.cacheContext(), q.readCacheKey(sqlText, args, dest), payload, q.cacheTTL, tags); err != nil {
		q.logCacheWarning("query cache write failed: %v", err)
	}
}

func encodeCachedQueryResult(dest any) ([]byte, error) {
	var data bytes.Buffer
	if err := gob.NewEncoder(&data).Encode(dest); err != nil {
		return nil, err
	}
	payload := cachedQueryResult{
		DestinationType:     cacheTypeKey(reflect.TypeOf(dest)),
		Data:                data.Bytes(),
		EmptyValueWasNonNil: cacheDestinationWasNonNilEmpty(dest),
	}
	var encoded bytes.Buffer
	if err := gob.NewEncoder(&encoded).Encode(payload); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}

func decodeCachedQueryResult(encoded []byte, dest any) error {
	var payload cachedQueryResult
	if err := gob.NewDecoder(bytes.NewReader(encoded)).Decode(&payload); err != nil {
		return err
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
