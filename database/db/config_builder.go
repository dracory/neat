package db

import (
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	contracts "github.com/dracory/neat/contracts/database"
)

// GetString implements config.Config interface for DBConfig.
func (c *DBConfig) GetString(path string, defaultValue ...any) string {
	switch path {
	case "database.default":
		if c.Default != "" {
			return c.Default
		}
		if len(defaultValue) > 0 {
			return defaultValue[0].(string)
		}
		return ""
	}

	// Handle connection-specific paths
	if strings.HasPrefix(path, "database.connections.") {
		parts := splitPath(path)
		if len(parts) >= 4 {
			connName := parts[2]
			field := parts[3]

			conn, ok := c.Connections[connName]
			if !ok && len(defaultValue) > 0 {
				return defaultValue[0].(string)
			}

			switch field {
			case "driver":
				return conn.Driver.String()
			case "prefix":
				return conn.Prefix
			case "dsn":
				return conn.Dsn
			case "host":
				return conn.Host
			case "port":
				return fmt.Sprintf("%d", conn.Port)
			case "username":
				return conn.Username
			case "password":
				return conn.Password
			case "charset":
				return conn.Charset
			case "schema":
				if conn.Schema != "" {
					return conn.Schema
				}
				if len(defaultValue) > 0 {
					return defaultValue[0].(string)
				}
				return "public"
			case "loc":
				return conn.Loc
			case "sslmode":
				return conn.SSLMode
			case "timezone":
				return conn.Timezone
			case "database":
				return conn.Database
			}
		}
	}

	if len(defaultValue) > 0 {
		return defaultValue[0].(string)
	}
	return ""
}

// GetInt implements config.Config interface for DBConfig.
func (c *DBConfig) GetInt(path string, defaultValue ...any) int {
	switch path {
	case "database.pool.max_idle_conns":
		if c.Pool.MaxIdleConns > 0 {
			return c.Pool.MaxIdleConns
		}
		if len(defaultValue) > 0 {
			return defaultValue[0].(int)
		}
		return 10
	case "database.pool.max_open_conns":
		if c.Pool.MaxOpenConns > 0 {
			return c.Pool.MaxOpenConns
		}
		if len(defaultValue) > 0 {
			return defaultValue[0].(int)
		}
		return 100
	case "database.pool.conn_max_idletime":
		if c.Pool.ConnMaxIdleTime > 0 {
			return c.Pool.ConnMaxIdleTime
		}
		if len(defaultValue) > 0 {
			return defaultValue[0].(int)
		}
		return 3600
	case "database.pool.conn_max_lifetime":
		if c.Pool.ConnMaxLifetime > 0 {
			return c.Pool.ConnMaxLifetime
		}
		if len(defaultValue) > 0 {
			return defaultValue[0].(int)
		}
		return 3600
	case "database.pool.query_timeout":
		if c.Pool.QueryTimeout > 0 {
			return c.Pool.QueryTimeout
		}
		if len(defaultValue) > 0 {
			return defaultValue[0].(int)
		}
		return 30 // Default 30 seconds
	}

	// Handle connection-specific port
	if strings.HasPrefix(path, "database.connections.") {
		parts := splitPath(path)
		if len(parts) >= 4 {
			connName := parts[2]
			field := parts[3]

			conn, ok := c.Connections[connName]
			if ok && field == "port" {
				return conn.Port
			}
		}
	}

	if len(defaultValue) > 0 {
		return defaultValue[0].(int)
	}
	return 0
}

// GetBool implements config.Config interface for DBConfig.
func (c *DBConfig) GetBool(path string, defaultValue ...any) bool {
	switch path {
	case "app.debug":
		return c.Debug
	}

	// Handle connection-specific bool fields
	if strings.HasPrefix(path, "database.connections.") {
		parts := splitPath(path)
		if len(parts) >= 4 {
			connName := parts[2]
			field := parts[3]

			conn, ok := c.Connections[connName]
			if ok {
				switch field {
				case "singular":
					return conn.Singular
				case "no_lower_case":
					return conn.NoLowerCase
				}
			}
		}
	}

	if len(defaultValue) > 0 {
		return defaultValue[0].(bool)
	}
	return false
}

// Get implements config.Config interface for DBConfig.
func (c *DBConfig) Get(path string, defaultValue ...any) any {
	// Handle connection-specific maps
	if strings.HasPrefix(path, "database.connections.") {
		parts := splitPath(path)
		if len(parts) >= 4 {
			connName := parts[2]
			field := parts[3]

			conn, ok := c.Connections[connName]
			if !ok {
				if len(defaultValue) > 0 {
					return defaultValue[0]
				}
				return nil
			}

			switch field {
			case "read":
				// Return single connection as array for simplicity
				return []any{conn}
			case "write":
				return []any{conn}
			case "name_replacer":
				return conn.NameReplacer
			}
		}
	}

	if len(defaultValue) > 0 {
		return defaultValue[0]
	}
	return nil
}

// Env implements config.Config interface for DBConfig (stub).
func (c *DBConfig) Env(envName string, defaultValue ...any) any {
	if len(defaultValue) > 0 {
		return defaultValue[0]
	}
	return nil
}

// Add implements config.Config interface for DBConfig (stub).
func (c *DBConfig) Add(name string, configuration any) {
	// Not implemented for standalone module
}

// splitPath splits a dot-separated path into its components.
func splitPath(path string) []string {
	var parts []string
	current := ""
	for _, ch := range path {
		if ch == '.' {
			if current != "" {
				parts = append(parts, current)
				current = ""
			}
		} else {
			current += string(ch)
		}
	}
	if current != "" {
		parts = append(parts, current)
	}
	return parts
}

// ConfigBuilder builds DSN strings from connection configuration.
type ConfigBuilder struct {
	config ConnectionConfig
}

// NewConfigBuilder creates a new ConfigBuilder.
func NewConfigBuilder(config ConnectionConfig) *ConfigBuilder {
	return &ConfigBuilder{config: config}
}

// BuildDSN builds a DSN string from the connection configuration.
func (b *ConfigBuilder) BuildDSN() (string, error) {
	// If DSN is already provided, use it
	if b.config.Dsn != "" {
		return b.config.Dsn, nil
	}

	switch b.config.Driver {
	case contracts.DriverMysql:
		return b.buildMySQLDSN()
	case contracts.DriverPostgres:
		return b.buildPostgresDSN()
	case contracts.DriverSqlite:
		return b.buildSQLiteDSN()
	case contracts.DriverSqlserver:
		return b.buildSQLServerDSN()
	case contracts.DriverTurso:
		return b.buildTursoDSN()
	case contracts.DriverOracle:
		return b.buildOracleDSN()
	case contracts.DriverArray:
		return b.buildSQLiteDSN()
	case contracts.DriverCSVDB:
		return b.buildCSVDBDSN()
	case contracts.DriverJSONDB:
		return b.buildJSONDBDSN()
	case contracts.DriverXMLDB:
		return b.buildXMLDBDSN()
	case contracts.DriverGODB:
		return b.buildGODBDSN()
	case contracts.DriverAztables:
		return b.buildAztablesDSN()
	default:
		return "", fmt.Errorf("unsupported driver: %s", b.config.Driver)
	}
}

// buildGODBDSN builds a DSN for the GODB driver. It always returns ":memory:"
// because the data is loaded from Go data structures compiled into the binary.
func (b *ConfigBuilder) buildGODBDSN() (string, error) {
	return ":memory:", nil
}

// buildAztablesDSN builds a DSN for the Azure Table Storage driver
// (aztablessql). The DSN is an Azure Storage connection string and must be
// provided verbatim via the Dsn field — there is no way to construct it from
// individual host/port/credential fields because the aztablessql driver
// expects the Azure SDK connection-string format. If no Dsn is set, an error
// is returned.
func (b *ConfigBuilder) buildAztablesDSN() (string, error) {
	if b.config.Dsn == "" {
		return "", fmt.Errorf("a DSN (Azure Storage connection string) is required for the %s driver", contracts.DriverAztables)
	}
	return b.config.Dsn, nil
}

// buildMySQLDSN builds a MySQL DSN string.
//
// The password is written verbatim — go-sql-driver's parser scans for the
// last '/' and last '@', so credentials containing '@', '/' or '?' still
// round-trip correctly and cannot inject a fake network address or extra
// parameters. The database name and parameter values are percent-encoded
// (the driver PathUnescape/QueryUnescape's them in ParseDSN). Deliberately
// hand-built rather than mysql.Config.FormatDSN so this package does not
// import the driver — the go-sql-driver dependency must only be referenced
// from the MySQL integration tests.
func (b *ConfigBuilder) buildMySQLDSN() (string, error) {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s",
		b.config.Username,
		b.config.Password,
		b.config.Host,
		b.config.Port,
		url.PathEscape(b.config.Database),
	)

	params := []string{}
	charset := b.config.Charset
	if charset == "" {
		charset = "utf8mb4"
	}
	params = append(params, "charset="+url.QueryEscape(charset))
	// parseTime=true is required for the MySQL driver to return time.Time values
	// for DATETIME/TIMESTAMP columns instead of []uint8 byte slices.
	params = append(params, "parseTime=true")
	if b.config.Loc != "" {
		params = append(params, "loc="+url.QueryEscape(b.config.Loc))
	}
	if tlsMode := mysqlTLSConfig(b.config.SSLMode); tlsMode != "" {
		params = append(params, "tls="+url.QueryEscape(tlsMode))
	}

	if len(params) > 0 {
		dsn += "?" + strings.Join(params, "&")
	}

	return dsn, nil
}

// mysqlTLSConfig maps the generic SSLMode values to go-sql-driver's tls
// parameter. require means encryption is mandatory but the certificate is not
// verified, matching PostgreSQL and MySQL semantics; verify-ca and verify-full
// use the driver's verified TLS mode because it has no CA-only built-in mode.
// Native tls values and custom registered TLS config names pass through.
func mysqlTLSConfig(sslMode string) string {
	trimmed := strings.TrimSpace(sslMode)
	switch strings.ToLower(trimmed) {
	case "":
		return ""
	case "disable":
		return "false"
	case "allow", "prefer":
		return "preferred"
	case "require":
		return "skip-verify"
	case "verify-ca", "verify-full":
		return "true"
	default:
		return trimmed
	}
}

// buildPostgresDSN builds a PostgreSQL DSN string in URL form.
// libpq accepts postgres:// URIs; building via url.URL guarantees every
// component is escaped so values cannot inject additional connection
// parameters (e.g. a password containing " sslmode=disable").
func (b *ConfigBuilder) buildPostgresDSN() (string, error) {
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(b.config.Username, b.config.Password),
		Host:   net.JoinHostPort(b.config.Host, strconv.Itoa(b.config.Port)),
		Path:   "/" + b.config.Database,
	}

	params := url.Values{}
	if b.config.Schema != "" {
		params.Set("search_path", b.config.Schema)
	}
	if b.config.SSLMode != "" {
		params.Set("sslmode", b.config.SSLMode)
	}
	if b.config.Timezone != "" {
		params.Set("TimeZone", b.config.Timezone)
	}
	u.RawQuery = params.Encode()

	return u.String(), nil
}

// buildSQLiteDSN builds a SQLite DSN string.
func (b *ConfigBuilder) buildSQLiteDSN() (string, error) {
	// SQLite DSN is just the file path
	if b.config.Database == "" {
		return ":memory:", nil
	}
	return b.config.Database, nil
}

// buildXMLDBDSN builds a DSN for the XMLDB driver. The DSN is the directory
// path containing .xml files. If empty, an empty in-memory SQLite database
// is returned (no directory scanned). This is semantically distinct from
// buildSQLiteDSN, even though the logic is identical — the Database field
// holds a directory path, not a file path.
func (b *ConfigBuilder) buildXMLDBDSN() (string, error) {
	if b.config.Database == "" {
		return ":memory:", nil
	}
	return b.config.Database, nil
}

// buildJSONDBDSN builds a DSN for the JSONDB driver. The DSN is the directory
// path containing .json/.jsonl/.ndjson files. If empty, an empty in-memory
// SQLite database is returned (no directory scanned). This is semantically
// distinct from buildSQLiteDSN, even though the logic is identical — the
// Database field holds a directory path, not a file path.
func (b *ConfigBuilder) buildJSONDBDSN() (string, error) {
	if b.config.Database == "" {
		return ":memory:", nil
	}
	return b.config.Database, nil
}

// buildCSVDBDSN builds a DSN for the CSVDB driver. The DSN is the directory
// path containing .csv files. If empty, an empty in-memory SQLite database
// is returned (no directory scanned). This is semantically distinct from
// buildSQLiteDSN (which expects a file path), even though the logic is
// identical — the Database field holds a directory path, not a file path.
func (b *ConfigBuilder) buildCSVDBDSN() (string, error) {
	if b.config.Database == "" {
		return ":memory:", nil
	}
	return b.config.Database, nil
}

// buildSQLServerDSN builds a SQL Server DSN string. Components are escaped
// via url.URL so values cannot inject query parameters (e.g. a database
// name containing "&encrypt=disable").
func (b *ConfigBuilder) buildSQLServerDSN() (string, error) {
	u := &url.URL{
		Scheme: "sqlserver",
		User:   url.UserPassword(b.config.Username, b.config.Password),
		Host:   net.JoinHostPort(b.config.Host, strconv.Itoa(b.config.Port)),
	}
	params := url.Values{}
	params.Set("database", b.config.Database)
	u.RawQuery = params.Encode()
	return u.String(), nil
}

// buildTursoDSN builds a Turso DSN string.
func (b *ConfigBuilder) buildTursoDSN() (string, error) {
	// Turso uses libsql:// or file:// format
	db := b.config.Database
	if !strings.HasPrefix(db, "libsql://") && !strings.HasPrefix(db, "file://") {
		db = "libsql://" + db
	}

	// If auth token is provided, append it (skip for file:// URLs which are local)
	if b.config.Password != "" && !strings.HasPrefix(db, "file://") {
		separator := "?"
		if strings.Contains(db, "?") {
			separator = "&"
		}
		return fmt.Sprintf("%s%sauthToken=%s", db, separator, url.QueryEscape(b.config.Password)), nil
	}

	return db, nil
}

// buildOracleDSN builds an Oracle DSN string.
// Oracle connection string format: oracle://user:pass@host:port/service.
// Credentials are escaped via url.UserPassword so special characters cannot
// corrupt the authority section.
func (b *ConfigBuilder) buildOracleDSN() (string, error) {
	u := &url.URL{
		Scheme: "oracle",
		User:   url.UserPassword(b.config.Username, b.config.Password),
		Host:   net.JoinHostPort(b.config.Host, strconv.Itoa(b.config.Port)),
		Path:   "/" + b.config.Database,
	}
	return u.String(), nil
}

// ReplicaConfig holds host/port/credentials for a single read or write replica.
type ReplicaConfig struct {
	Host     string
	Port     int
	Database string
	Username string
	Password string
}

// ConnectionConfig represents a database connection configuration.
type ConnectionConfig struct {
	Driver       contracts.Driver
	Dsn          string
	Host         string
	Port         int
	Database     string
	Username     string
	Password     string
	Charset      string
	Schema       string
	SSLMode      string
	Loc          string
	Timezone     string
	Prefix       string
	Singular     bool
	NoLowerCase  bool
	NameReplacer any
	Read         []ReplicaConfig // read replicas; if non-empty, SELECTs are routed here
	Write        []ReplicaConfig // write primaries; if non-empty, mutating queries go here
	Tables       any             // GODB: godb.Tables or []godb.Table; ignored by other drivers
	FS           fs.FS           // CSVDB/JSONDB/XMLDB: embedded filesystem (embed.FS / fs.FS); ignored by other drivers
}

// String returns a string representation of ConnectionConfig with password masked.
func (c ConnectionConfig) String() string {
	return fmt.Sprintf("{Driver: %s, Host: %s, Port: %d, Database: %s, Username: %s, Password: ***}",
		c.Driver, c.Host, c.Port, c.Database, c.Username)
}

// Validate checks that the connection configuration has all required fields for the driver.
// If a DSN is provided directly, driver-specific field validation is skipped.
func (c *ConnectionConfig) Validate() error {
	if c.Driver == "" {
		return fmt.Errorf("driver is required")
	}
	if c.Dsn != "" {
		return nil
	}
	switch c.Driver {
	case contracts.DriverSqlite, contracts.DriverArray, contracts.DriverCSVDB, contracts.DriverJSONDB, contracts.DriverXMLDB, contracts.DriverGODB:
		// database path is optional; empty defaults to :memory:
		// For CSVDB, JSONDB and XMLDB, the Database field holds the directory path.
		// For GODB, data is loaded from Tables.
		return nil
	case contracts.DriverAztables:
		// Azure Table Storage uses an Azure Storage connection string as DSN.
		// There are no individual host/port/credential fields to validate —
		// the Dsn field must be set.
		if c.Dsn == "" {
			return fmt.Errorf("a DSN (Azure Storage connection string) is required for %s driver", c.Driver)
		}
		return nil
	case contracts.DriverMysql:
		if c.Host == "" {
			return fmt.Errorf("host is required for %s driver", c.Driver)
		}
		if c.Database == "" {
			return fmt.Errorf("database name is required for %s driver", c.Driver)
		}
		if c.Username == "" {
			return fmt.Errorf("username is required for %s driver", c.Driver)
		}
	case contracts.DriverPostgres:
		if c.Host == "" {
			return fmt.Errorf("host is required for %s driver", c.Driver)
		}
		if c.Database == "" {
			return fmt.Errorf("database name is required for %s driver", c.Driver)
		}
		if c.Username == "" {
			return fmt.Errorf("username is required for %s driver", c.Driver)
		}
	case contracts.DriverSqlserver:
		if c.Host == "" {
			return fmt.Errorf("host is required for %s driver", c.Driver)
		}
		if c.Database == "" {
			return fmt.Errorf("database name is required for %s driver", c.Driver)
		}
	case contracts.DriverTurso:
		if c.Database == "" {
			return fmt.Errorf("database URL is required for %s driver", c.Driver)
		}
	case contracts.DriverOracle:
		if c.Host == "" {
			return fmt.Errorf("host is required for %s driver", c.Driver)
		}
		if c.Database == "" {
			return fmt.Errorf("database/service name is required for %s driver", c.Driver)
		}
	default:
		return fmt.Errorf("unsupported driver: %s", c.Driver)
	}
	return nil
}

// PoolConfig represents connection pool configuration.
type PoolConfig struct {
	MaxIdleConns    int
	MaxOpenConns    int
	ConnMaxLifetime int // seconds
	ConnMaxIdleTime int // seconds
	QueryTimeout    int // seconds (default: 30)
}

// DBConfig represents the database configuration.
type DBConfig struct {
	Default       string
	Connections   map[string]ConnectionConfig
	Pool          PoolConfig
	Debug         bool
	SlowThreshold int // slow query threshold in milliseconds (0 = disabled)
	// TimeLocation is the location time values are converted to before being
	// written or compared (nil = UTC).
	TimeLocation *time.Location
}

// Validate checks that the database configuration has all required fields.
// It verifies that at least one connection is configured, the default connection
// exists, and each connection's driver-specific requirements are met.
func (c *DBConfig) Validate() error {
	if len(c.Connections) == 0 {
		return fmt.Errorf("at least one database connection is required")
	}
	defaultConn := c.Default
	if defaultConn == "" {
		for name := range c.Connections {
			defaultConn = name
			break
		}
	}
	if _, ok := c.Connections[defaultConn]; !ok {
		return fmt.Errorf("default connection %q not found in connections", defaultConn)
	}
	for name, conn := range c.Connections {
		connCopy := conn
		if err := connCopy.Validate(); err != nil {
			return fmt.Errorf("connection %q: %w", name, err)
		}
	}
	return nil
}
