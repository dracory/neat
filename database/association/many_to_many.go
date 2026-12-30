package association

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dracory/neat/contracts/database/orm"
	neatdriver "github.com/dracory/neat/database/driver"
	"github.com/dracory/neat/support/str"
)

var safePivotColumnType = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\([0-9]+(,[0-9]+)?\))?( [A-Za-z][A-Za-z0-9_]*)*$`)

// ManyToManyConfig contains the table and key configuration for a many-to-many relationship.
type ManyToManyConfig struct {
	PivotTable      string
	ForeignPivotKey string
	RelatedPivotKey string
	LocalKey        string
	RelatedKey      string
	Timestamps      bool
}

// PivotColumn describes an additional column for EnsurePivotTable.
type PivotColumn struct {
	Name string
	Type string
}

// ParseManyToManyTag parses a many-to-many relation tag.
// Supported forms:
//
//	neat:"many_to_many:user_roles"
//	neat:"many_to_many:user_roles;foreignPivotKey:user_id;relatedPivotKey:role_id;localKey:id;relatedKey:id"
//
// The many2many prefix is also accepted for familiarity with other ORMs.
func ParseManyToManyTag(tag string) (ManyToManyConfig, bool) {
	var cfg ManyToManyConfig
	if tag == "" {
		return cfg, false
	}

	parts := strings.Split(tag, ";")
	first := strings.TrimSpace(parts[0])
	prefix := ""
	for _, candidate := range []string{"many_to_many:", "many2many:"} {
		if strings.HasPrefix(first, candidate) {
			prefix = candidate
			break
		}
	}
	if prefix == "" {
		return cfg, false
	}

	cfg.PivotTable = strings.TrimSpace(strings.TrimPrefix(first, prefix))
	for _, part := range parts[1:] {
		key, value, ok := strings.Cut(strings.TrimSpace(part), ":")
		if !ok || key == "" {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.ReplaceAll(key, "_", "")) {
		case "pivottable":
			cfg.PivotTable = value
		case "foreignpivotkey":
			cfg.ForeignPivotKey = value
		case "relatedpivotkey":
			cfg.RelatedPivotKey = value
		case "localkey":
			cfg.LocalKey = value
		case "relatedkey":
			cfg.RelatedKey = value
		case "timestamps", "withtimestamps":
			cfg.Timestamps = value == "" || value == "1" || strings.EqualFold(value, "true") || strings.EqualFold(value, "yes")
		}
	}

	return cfg, true
}

// ManyToMany represents a many-to-many relationship through a pivot table.
// The pivot table stores one row for each pair of parent and related keys.
//
// Example: A User has many Roles through user_roles.
//   - users table has id primary key
//   - roles table has id primary key
//   - user_roles table has user_id and role_id pivot keys
type ManyToMany struct {
	*Association
	pivotTable      string
	foreignPivotKey string
	relatedPivotKey string
	localKey        string
	relatedKey      string
	timestamps      bool
}

// NewManyToMany creates a new ManyToMany association.
// Empty key names are inferred using Neat conventions: local and related keys
// default to id, and pivot keys default to <parent_type>_id and <related_type>_id.
func NewManyToMany(query orm.Query, model any, association, pivotTable, foreignPivotKey, relatedPivotKey, localKey, relatedKey string) *ManyToMany {
	m := &ManyToMany{
		Association:     NewAssociation(query, model, association),
		pivotTable:      pivotTable,
		foreignPivotKey: foreignPivotKey,
		relatedPivotKey: relatedPivotKey,
		localKey:        localKey,
		relatedKey:      relatedKey,
	}
	m.applyDefaults()
	return m
}

// NewManyToManyFromConfig creates a many-to-many association from parsed configuration.
func NewManyToManyFromConfig(query orm.Query, model any, association string, cfg ManyToManyConfig) *ManyToMany {
	manyToMany := NewManyToMany(query, model, association, cfg.PivotTable, cfg.ForeignPivotKey, cfg.RelatedPivotKey, cfg.LocalKey, cfg.RelatedKey)
	manyToMany.timestamps = cfg.Timestamps
	return manyToMany
}

// WithPivotTimestamps makes future Attach and Sync operations write created_at and updated_at pivot columns.
func (m *ManyToMany) WithPivotTimestamps() *ManyToMany {
	m.timestamps = true
	return m
}

// PivotTable returns the pivot table name.
func (m *ManyToMany) PivotTable() string {
	return m.pivotTable
}

// ForeignPivotKey returns the pivot column pointing at the parent model.
func (m *ManyToMany) ForeignPivotKey() string {
	return m.foreignPivotKey
}

// RelatedPivotKey returns the pivot column pointing at the related model.
func (m *ManyToMany) RelatedPivotKey() string {
	return m.relatedPivotKey
}

// LocalKey returns the parent model key column.
func (m *ManyToMany) LocalKey() string {
	return m.localKey
}

// RelatedKey returns the related model key column.
func (m *ManyToMany) RelatedKey() string {
	return m.relatedKey
}

// Find loads related models connected through the pivot table.
func (m *ManyToMany) Find(out any, conds ...any) error {
	outValue := reflect.ValueOf(out)
	if outValue.Kind() != reflect.Pointer || outValue.IsNil() || outValue.Elem().Kind() != reflect.Slice {
		return fmt.Errorf("many-to-many Find destination must be a pointer to a slice")
	}

	localKeyValue, err := m.getLocalKeyValue()
	if err != nil {
		return fmt.Errorf("failed to get local key value: %w", err)
	}

	relatedIDs, err := m.relatedIDs(localKeyValue)
	if err != nil {
		return err
	}

	if len(relatedIDs) == 0 {
		outValue.Elem().Set(reflect.MakeSlice(outValue.Elem().Type(), 0, 0))
		return nil
	}

	relatedModel := m.zeroRelatedModel()
	if relatedModel == nil {
		return fmt.Errorf("could not infer related model type for many-to-many association %s", m.association)
	}
	if !isValidIdentifier(m.relatedKey) {
		return fmt.Errorf("invalid related key identifier: %s", m.relatedKey)
	}
	query := m.Query().Model(relatedModel).Select("*")
	query = m.whereRelatedKeyIn(query, relatedIDs)
	if len(conds) > 0 {
		if condition, ok := conds[0].(string); ok && len(conds) > 1 {
			query = query.Where(groupOptionalManyToManyCondition(condition), conds[1:]...)
		} else {
			for _, cond := range conds {
				if condition, ok := cond.(string); ok {
					query = query.Where(groupOptionalManyToManyCondition(condition))
				} else {
					query = query.Where(cond)
				}
			}
		}
	}

	return query.Get(out)
}

func (m *ManyToMany) whereRelatedKeyIn(query orm.Query, relatedIDs []any) orm.Query {
	if m.dialect() != "oracle" || len(relatedIDs) <= 1000 {
		return query.WhereIn(m.relatedKey, relatedIDs)
	}
	sql, args := buildPositiveInChunksSQL(m.relatedKey, m.dialect(), relatedIDs, 1000)
	return query.Where(sql, args...)
}

func buildPositiveInChunksSQL(column, dialect string, values []any, chunkSize int) (string, []any) {
	if len(values) == 0 {
		return "1 = 0", nil
	}
	quotedColumn := quoteAssociationIdentifier(column, dialect)
	parts := make([]string, 0, (len(values)+chunkSize-1)/chunkSize)
	args := make([]any, 0, len(values))
	for start := 0; start < len(values); start += chunkSize {
		end := start + chunkSize
		if end > len(values) {
			end = len(values)
		}
		placeholders := make([]string, end-start)
		for i, value := range values[start:end] {
			placeholders[i] = "?"
			args = append(args, value)
		}
		parts = append(parts, fmt.Sprintf("%s IN (%s)", quotedColumn, strings.Join(placeholders, ", ")))
	}
	if len(parts) == 1 {
		return parts[0], args
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// Attach attaches related models or IDs to the parent model through the pivot table.
// Existing pivot rows are left unchanged.
func (m *ManyToMany) Attach(values ...any) error {
	values = expandVariadicValues(values)
	if len(values) == 0 {
		return fmt.Errorf("no values provided to attach")
	}

	localKeyValue, err := m.getLocalKeyValue()
	if err != nil {
		return fmt.Errorf("failed to get local key value: %w", err)
	}

	for _, value := range values {
		relatedKeyValue, err := m.getRelatedKeyValue(value)
		if err != nil {
			return err
		}
		if err := m.attachOne(localKeyValue, relatedKeyValue, nil); err != nil {
			return err
		}
	}
	return nil
}

// AttachWithPivot attaches one related model or ID and writes additional pivot columns.
func (m *ManyToMany) AttachWithPivot(value any, pivotData map[string]any) error {
	localKeyValue, err := m.getLocalKeyValue()
	if err != nil {
		return fmt.Errorf("failed to get local key value: %w", err)
	}
	relatedKeyValue, err := m.getRelatedKeyValue(value)
	if err != nil {
		return err
	}
	return m.attachOne(localKeyValue, relatedKeyValue, pivotData)
}

// Append is an alias for Attach.
func (m *ManyToMany) Append(values ...any) error {
	return m.Attach(values...)
}

// Detach removes pivot rows for the given related models or IDs.
func (m *ManyToMany) Detach(values ...any) error {
	values = expandVariadicValues(values)
	if len(values) == 0 {
		return fmt.Errorf("no values provided to detach")
	}

	localKeyValue, err := m.getLocalKeyValue()
	if err != nil {
		return fmt.Errorf("failed to get local key value: %w", err)
	}

	relatedIDs := make([]any, 0, len(values))
	for _, value := range values {
		relatedKeyValue, err := m.getRelatedKeyValue(value)
		if err != nil {
			return err
		}
		relatedIDs = append(relatedIDs, normalizeKeyValue(relatedKeyValue))
	}

	if err := m.validatePivotIdentifiers(); err != nil {
		return err
	}
	chunkSize := len(relatedIDs)
	if m.dialect() == "oracle" && chunkSize > 1000 {
		chunkSize = 1000
	}
	args := make([]any, 0, len(relatedIDs)+1)
	args = append(args, localKeyValue)
	groups := make([]string, 0, (len(relatedIDs)+chunkSize-1)/chunkSize)
	placeholderIndex := 2
	for start := 0; start < len(relatedIDs); start += chunkSize {
		end := start + chunkSize
		if end > len(relatedIDs) {
			end = len(relatedIDs)
		}
		placeholders := make([]string, end-start)
		for i, id := range relatedIDs[start:end] {
			placeholders[i] = m.placeholder(placeholderIndex)
			placeholderIndex++
			args = append(args, id)
		}
		groups = append(groups, fmt.Sprintf("%s IN (%s)", m.relatedPivotKey, strings.Join(placeholders, ", ")))
	}
	sql := fmt.Sprintf("DELETE FROM %s WHERE %s = %s AND (%s)",
		m.pivotTable, m.foreignPivotKey, m.placeholder(1), strings.Join(groups, " OR "))
	_, err = m.Query().Exec(sql, args...)
	if err != nil {
		return fmt.Errorf("failed to detach many-to-many values: %w", err)
	}
	return nil
}

// Delete is an alias for Detach.
func (m *ManyToMany) Delete(values ...any) error {
	return m.Detach(values...)
}

// Sync makes the pivot rows for the parent exactly match the given related models or IDs.
// Passing no values clears the relationship.
func (m *ManyToMany) Sync(values ...any) error {
	values = expandVariadicValues(values)

	localKeyValue, err := m.getLocalKeyValue()
	if err != nil {
		return fmt.Errorf("failed to get local key value: %w", err)
	}

	desired := make([]any, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		relatedKeyValue, err := m.getRelatedKeyValue(value)
		if err != nil {
			return err
		}
		normalized := normalizeKeyValue(relatedKeyValue)
		identity := keyIdentity(normalized)
		if seen[identity] {
			continue
		}
		seen[identity] = true
		desired = append(desired, normalized)
	}

	return m.Query().Transaction(func(tx orm.Query) error {
		txManyToMany := *m
		txManyToMany.Association = NewAssociation(tx, m.model, m.association)

		// Serialize exact replacements for the same parent before changing
		// pivot rows, preventing concurrent Sync calls from interleaving their
		// delete/insert decisions.
		if err := txManyToMany.lockParentRow(localKeyValue); err != nil {
			return err
		}

		// Let the database decide key equality. This preserves rows that match a
		// desired key under the pivot column's collation/type rules instead of
		// deleting them because their Go representations differ.
		if err := txManyToMany.detachExcept(localKeyValue, desired); err != nil {
			return err
		}
		for _, id := range desired {
			if err := txManyToMany.attachOne(localKeyValue, id, nil); err != nil {
				return err
			}
		}
		return nil
	})
}

func (m *ManyToMany) lockParentRow(localKeyValue any) error {
	parent := m.zeroParentModel()
	if parent == nil {
		return fmt.Errorf("could not infer parent model type for many-to-many association %s", m.association)
	}
	parentTable := inferAssociationTableName(parent)
	if parentTable == "" {
		return fmt.Errorf("could not infer parent table for many-to-many association %s", m.association)
	}

	switch m.dialect() {
	case "postgres", "mysql", "cockroachdb", "oracle", "sqlserver":
		return m.lockParentRowWithSelect(parentTable, localKeyValue)
	default:
		// SQLite does not support row locking, but a zero-row write still
		// upgrades the transaction to a write transaction without modifying
		// parent or pivot data. Other lightweight drivers treat it as a no-op.
		return m.acquirePivotWriteLock()
	}
}

func (m *ManyToMany) acquirePivotWriteLock() error {
	if err := m.validatePivotIdentifiers(); err != nil {
		return err
	}
	sql := fmt.Sprintf("DELETE FROM %s WHERE 1 = 0", m.pivotTable)
	if _, err := m.Query().Exec(sql); err != nil {
		return fmt.Errorf("failed to acquire pivot write lock for many-to-many sync: %w", err)
	}
	return nil
}

func (m *ManyToMany) lockParentRowWithSelect(parentTable string, localKeyValue any) error {
	if !isValidIdentifier(m.localKey) {
		return fmt.Errorf("invalid local key identifier: %s", m.localKey)
	}
	sql, err := buildParentLockSQL(parentTable, m.localKey, m.dialect(), m.placeholder(1))
	if err != nil {
		return err
	}
	var rows []map[string]any
	if err := m.Query().Raw(sql, localKeyValue).Scan(&rows); err != nil {
		return fmt.Errorf("failed to lock parent row for many-to-many sync: %w", err)
	}
	return nil
}

func buildParentLockSQL(parentTable, localKey, dialect, placeholder string) (string, error) {
	tableSQL, err := quoteAssociationTableName(parentTable, dialect)
	if err != nil {
		return "", err
	}
	keySQL := quoteAssociationIdentifier(localKey, dialect)
	fromTarget := tableSQL
	lockClause := " FOR UPDATE"
	if dialect == "sqlserver" {
		fromTarget += " WITH (UPDLOCK, HOLDLOCK)"
		lockClause = ""
	}
	return fmt.Sprintf("SELECT %s FROM %s WHERE %s = %s%s", keySQL, fromTarget, keySQL, placeholder, lockClause), nil
}

func quoteAssociationTableName(table string, dialect string) (string, error) {
	parts := strings.Split(table, ".")
	quoted := make([]string, len(parts))
	for i, part := range parts {
		if part == "" {
			return "", fmt.Errorf("invalid parent table identifier: %s", table)
		}
		quoted[i] = quoteLooseAssociationIdentifier(part, dialect)
	}
	return strings.Join(quoted, "."), nil
}

func associationIdentifierQuoteChar(dialect string) string {
	if dialect == "mysql" {
		return "`"
	}
	return `"`
}

func quoteAssociationIdentifier(identifier string, dialect string) string {
	if dialect == "oracle" {
		identifier = strings.ToUpper(identifier)
	}
	quote := associationIdentifierQuoteChar(dialect)
	return quote + strings.ReplaceAll(identifier, quote, quote+quote) + quote
}

func quoteLooseAssociationIdentifier(identifier string, dialect string) string {
	if dialect == "oracle" {
		identifier = strings.ToUpper(identifier)
	}
	quote := associationIdentifierQuoteChar(dialect)
	if isSafelyQuotedAssociationIdentifier(identifier, quote) {
		return identifier
	}
	return quote + strings.ReplaceAll(identifier, quote, quote+quote) + quote
}

func isSafelyQuotedAssociationIdentifier(identifier, quote string) bool {
	if len(identifier) < 2 || !strings.HasPrefix(identifier, quote) || !strings.HasSuffix(identifier, quote) {
		return false
	}
	inner := identifier[len(quote) : len(identifier)-len(quote)]
	for i := 0; i < len(inner); {
		if strings.HasPrefix(inner[i:], quote+quote) {
			i += len(quote) * 2
			continue
		}
		if strings.HasPrefix(inner[i:], quote) {
			return false
		}
		i++
	}
	return true
}

func inferAssociationTableName(model any) string {
	if tabler, ok := model.(interface{ TableName() string }); ok {
		return tabler.TableName()
	}
	t := reflect.TypeOf(model)
	if t == nil {
		return ""
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		t = t.Elem()
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
	}
	if t.Kind() != reflect.Struct {
		return ""
	}
	tableName := str.Of(t.Name()).Snake().String()
	if !strings.HasSuffix(tableName, "s") {
		tableName += "s"
	}
	return tableName
}

func (m *ManyToMany) zeroParentModel() any {
	t := reflect.TypeOf(m.model)
	if t == nil {
		return nil
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		t = t.Elem()
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	return reflect.New(t).Interface()
}

func (m *ManyToMany) detachExcept(localKeyValue any, desired []any) error {
	if err := m.validatePivotIdentifiers(); err != nil {
		return err
	}
	sql, args := buildDetachExceptSQL(m.dialect(), m.pivotTable, m.foreignPivotKey, m.relatedPivotKey, localKeyValue, desired, m.placeholder)
	if _, err := m.Query().Exec(sql, args...); err != nil {
		if len(desired) == 0 {
			return fmt.Errorf("failed to clear many-to-many association during sync: %w", err)
		}
		return fmt.Errorf("failed to remove stale many-to-many rows during sync: %w", err)
	}
	return nil
}

func buildDetachExceptSQL(dialect, pivotTable, foreignPivotKey, relatedPivotKey string, localKeyValue any, desired []any, placeholder func(int) string) (string, []any) {
	if len(desired) == 0 {
		return fmt.Sprintf("DELETE FROM %s WHERE %s = %s", pivotTable, foreignPivotKey, placeholder(1)), []any{localKeyValue}
	}

	chunkSize := len(desired)
	if dialect == "oracle" && chunkSize > 1000 {
		// Oracle allows at most 1,000 expressions in one IN list.
		chunkSize = 1000
	}
	args := make([]any, 0, len(desired)+1)
	args = append(args, localKeyValue)
	groups := make([]string, 0, (len(desired)+chunkSize-1)/chunkSize)
	placeholderIndex := 2
	for start := 0; start < len(desired); start += chunkSize {
		end := start + chunkSize
		if end > len(desired) {
			end = len(desired)
		}
		placeholders := make([]string, end-start)
		for i, id := range desired[start:end] {
			placeholders[i] = placeholder(placeholderIndex)
			placeholderIndex++
			args = append(args, id)
		}
		groups = append(groups, fmt.Sprintf("%s NOT IN (%s)", relatedPivotKey, strings.Join(placeholders, ", ")))
	}
	return fmt.Sprintf("DELETE FROM %s WHERE %s = %s AND (%s)",
		pivotTable, foreignPivotKey, placeholder(1), strings.Join(groups, " AND ")), args
}

// Replace is an alias for Sync.
func (m *ManyToMany) Replace(values ...any) error {
	return m.Sync(values...)
}

// Clear removes all pivot rows for the parent model.
func (m *ManyToMany) Clear() error {
	localKeyValue, err := m.getLocalKeyValue()
	if err != nil {
		return fmt.Errorf("failed to get local key value: %w", err)
	}
	if err := m.validatePivotIdentifiers(); err != nil {
		return err
	}
	sql := fmt.Sprintf("DELETE FROM %s WHERE %s = %s", m.pivotTable, m.foreignPivotKey, m.placeholder(1))
	_, err = m.Query().Exec(sql, localKeyValue)
	if err != nil {
		return fmt.Errorf("failed to clear many-to-many association: %w", err)
	}
	return nil
}

// PivotRows returns the raw pivot rows for the parent model, including custom pivot columns.
func (m *ManyToMany) PivotRows() ([]map[string]any, error) {
	localKeyValue, err := m.getLocalKeyValue()
	if err != nil {
		return nil, fmt.Errorf("failed to get local key value: %w", err)
	}
	if err := m.validatePivotIdentifiers(); err != nil {
		return nil, err
	}
	sql := fmt.Sprintf("SELECT * FROM %s WHERE %s = %s", m.pivotTable, m.foreignPivotKey, m.placeholder(1))
	var rows []map[string]any
	if err := m.Query().Raw(sql, localKeyValue).Scan(&rows); err != nil {
		return nil, fmt.Errorf("failed to load many-to-many pivot rows: %w", err)
	}
	for _, row := range rows {
		for column, value := range row {
			row[column] = normalizeKeyValue(value)
		}
	}
	return rows, nil
}

// Count returns the number of pivot rows for the parent model.
func (m *ManyToMany) Count() int64 {
	localKeyValue, err := m.getLocalKeyValue()
	if err != nil {
		return 0
	}
	count, err := m.countPivotRows(localKeyValue, nil)
	if err != nil {
		return 0
	}
	return count
}

// EnsurePivotTable creates the pivot table when it does not already exist.
// Additional columns may be supplied with database-native type names. The two
// pivot keys form the composite primary key, which also prevents duplicates.
func (m *ManyToMany) EnsurePivotTable(withTimestamps bool, additionalColumns ...PivotColumn) error {
	if err := m.validatePivotIdentifiers(); err != nil {
		return err
	}

	exists, err := m.pivotTableExists()
	if err == nil && exists {
		return nil
	}

	dialect := m.dialect()

	localType, err := m.sqlKeyType(m.model, m.localKey, dialect)
	if err != nil {
		return err
	}
	relatedModel := m.zeroRelatedModel()
	if relatedModel == nil {
		return fmt.Errorf("could not infer related model type for many-to-many association %s", m.association)
	}
	relatedType, err := m.sqlKeyType(relatedModel, m.relatedKey, dialect)
	if err != nil {
		return err
	}

	definitions := []string{
		fmt.Sprintf("%s %s NOT NULL", m.foreignPivotKey, localType),
		fmt.Sprintf("%s %s NOT NULL", m.relatedPivotKey, relatedType),
	}
	seen := map[string]bool{
		strings.ToLower(m.foreignPivotKey): true,
		strings.ToLower(m.relatedPivotKey): true,
	}
	for _, column := range additionalColumns {
		if !isValidIdentifier(column.Name) {
			return fmt.Errorf("invalid pivot column identifier: %s", column.Name)
		}
		if seen[strings.ToLower(column.Name)] {
			return fmt.Errorf("duplicate pivot column: %s", column.Name)
		}
		if !isSafeColumnType(column.Type) {
			return fmt.Errorf("invalid pivot column type for %s", column.Name)
		}
		seen[strings.ToLower(column.Name)] = true
		definitions = append(definitions, fmt.Sprintf("%s %s", column.Name, column.Type))
	}
	if withTimestamps {
		timestampType := "DATETIME"
		if dialect == "postgres" || dialect == "cockroachdb" || dialect == "oracle" {
			timestampType = "TIMESTAMP"
		}
		if !seen["created_at"] {
			definitions = append(definitions, "created_at "+timestampType)
		}
		if !seen["updated_at"] {
			definitions = append(definitions, "updated_at "+timestampType)
		}
	}
	definitions = append(definitions, fmt.Sprintf("PRIMARY KEY (%s, %s)", m.foreignPivotKey, m.relatedPivotKey))

	sql := fmt.Sprintf("CREATE TABLE %s (%s)", m.pivotTable, strings.Join(definitions, ", "))
	if _, err := m.Query().Exec(sql); err != nil {
		return fmt.Errorf("failed to create pivot table %s: %w", m.pivotTable, err)
	}
	return nil
}

func (m *ManyToMany) applyDefaults() {
	if m.localKey == "" {
		m.localKey = "id"
	}
	if m.relatedKey == "" {
		m.relatedKey = "id"
	}
	parentTypeName := m.modelTypeName(m.model)
	if m.foreignPivotKey == "" && parentTypeName != "" {
		m.foreignPivotKey = str.Of(parentTypeName).Snake().String() + "_id"
	}
	relationType := m.relationType()
	if m.relatedPivotKey == "" && relationType != nil {
		m.relatedPivotKey = str.Of(relationType.Name()).Snake().String() + "_id"
	}
	if m.pivotTable == "" && parentTypeName != "" && relationType != nil {
		parent := str.Of(parentTypeName).Snake().String()
		related := str.Of(relationType.Name()).Snake().String()
		if !strings.HasSuffix(related, "s") {
			related += "s"
		}
		m.pivotTable = parent + "_" + related
	}
}

func (m *ManyToMany) modelTypeName(model any) string {
	t := reflect.TypeOf(model)
	if t == nil {
		return ""
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Slice {
		t = t.Elem()
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
	}
	return t.Name()
}

func (m *ManyToMany) relationType() reflect.Type {
	v := reflect.ValueOf(m.model)
	if !v.IsValid() {
		return nil
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil
	}
	field := v.FieldByName(m.association)
	if !field.IsValid() {
		return nil
	}
	t := field.Type()
	if t.Kind() != reflect.Slice {
		return nil
	}
	t = t.Elem()
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	return t
}

func (m *ManyToMany) zeroRelatedModel() any {
	t := m.relationType()
	if t == nil {
		return nil
	}
	return reflect.New(t).Interface()
}

func (m *ManyToMany) getLocalKeyValue() (any, error) {
	return keyValueFromModel(m.model, m.localKey, "local", m.dialect())
}

func (m *ManyToMany) getRelatedKeyValue(value any) (any, error) {
	if isScalarKey(value) {
		return normalizeKeyValue(value), nil
	}
	keyValue, err := keyValueFromModel(value, m.relatedKey, "related", m.dialect())
	if err != nil {
		return nil, fmt.Errorf("failed to get related key value: %w", err)
	}
	return normalizeKeyValue(keyValue), nil
}

func groupOptionalManyToManyCondition(condition string) string {
	if containsSQLBooleanOr(condition) {
		return "( " + condition + ")"
	}
	return condition
}

// containsSQLBooleanOr reports whether OR appears outside string literals,
// quoted identifiers, and SQL comments. Parentheses are only needed then;
// wrapping simple predicates would trip the query builder's single-value
// condition validation.
func containsSQLBooleanOr(input string) bool {
	const (
		stateNormal = iota
		stateSingleQuote
		stateDoubleQuote
		stateBacktick
		stateLineComment
		stateBlockComment
	)
	state := stateNormal
	for i := 0; i < len(input); i++ {
		c := input[i]
		switch state {
		case stateSingleQuote:
			if c == '\'' {
				if i+1 < len(input) && input[i+1] == '\'' {
					i++
				} else {
					state = stateNormal
				}
			} else if c == '\\' && i+1 < len(input) {
				i++
			}
		case stateDoubleQuote:
			if c == '"' {
				if i+1 < len(input) && input[i+1] == '"' {
					i++
				} else {
					state = stateNormal
				}
			}
		case stateBacktick:
			if c == '`' {
				state = stateNormal
			}
		case stateLineComment:
			if c == '\n' || c == '\r' {
				state = stateNormal
			}
		case stateBlockComment:
			if c == '*' && i+1 < len(input) && input[i+1] == '/' {
				state = stateNormal
				i++
			}
		default:
			switch {
			case c == '\'':
				state = stateSingleQuote
			case c == '"':
				state = stateDoubleQuote
			case c == '`':
				state = stateBacktick
			case c == '-' && i+1 < len(input) && input[i+1] == '-':
				state = stateLineComment
				i++
			case c == '#':
				state = stateLineComment
			case c == '/' && i+1 < len(input) && input[i+1] == '*':
				state = stateBlockComment
				i++
			case isSQLWordByte(c):
				end := i + 1
				for end < len(input) && isSQLWordByte(input[end]) {
					end++
				}
				if strings.EqualFold(input[i:end], "or") {
					return true
				}
				i = end - 1
			}
		}
	}
	return false
}

func isSQLWordByte(c byte) bool {
	return c == '_' || c == '$' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func keyValueFromModel(model any, key string, label string, dialect string) (any, error) {
	v := reflect.ValueOf(model)
	if !v.IsValid() {
		return nil, fmt.Errorf("%s key model is nil", label)
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, fmt.Errorf("%s key model is nil", label)
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, fmt.Errorf("%s key model is not a struct", label)
	}
	field, _ := getFieldByTagOrNameForDialect(v, key, dialect)
	if !field.IsValid() {
		return nil, fmt.Errorf("%s key field %s not found", label, key)
	}
	if !field.CanInterface() {
		return nil, fmt.Errorf("%s key field %s is not accessible", label, key)
	}
	value := field.Interface()
	if value == nil {
		return nil, fmt.Errorf("%s key field %s is zero", label, key)
	}
	if reflect.ValueOf(value).IsZero() {
		return nil, fmt.Errorf("%s key field %s is zero", label, key)
	}
	return value, nil
}

func isScalarKey(value any) bool {
	if value == nil {
		return false
	}
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return false
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

func normalizeKeyValue(value any) any {
	if value == nil {
		return nil
	}
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer && !v.IsNil() {
		v = v.Elem()
		value = v.Interface()
	}
	if bytes, ok := value.([]byte); ok {
		return string(bytes)
	}
	return value
}

func keyIdentity(value any) string {
	value = normalizeKeyValue(value)
	v := reflect.ValueOf(value)
	if !v.IsValid() {
		return "<nil>"
	}
	switch v.Kind() {
	case reflect.String:
		return "s:" + v.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "n:" + strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "n:" + strconv.FormatUint(v.Uint(), 10)
	}
	return fmt.Sprintf("%T:%v", value, value)
}

func expandVariadicValues(values []any) []any {
	if len(values) != 1 {
		return values
	}
	v := reflect.ValueOf(values[0])
	if !v.IsValid() {
		return values
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return values
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Slice && v.Kind() != reflect.Array {
		return values
	}
	if v.Type().Elem().Kind() == reflect.Uint8 {
		return values
	}
	expanded := make([]any, 0, v.Len())
	for i := 0; i < v.Len(); i++ {
		expanded = append(expanded, v.Index(i).Interface())
	}
	return expanded
}

func (m *ManyToMany) attachOne(localKeyValue, relatedKeyValue any, pivotData map[string]any) error {
	exists, err := m.pivotRowExists(localKeyValue, relatedKeyValue)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	if err := m.validatePivotIdentifiers(); err != nil {
		return err
	}

	row := map[string]any{
		m.foreignPivotKey: localKeyValue,
		m.relatedPivotKey: relatedKeyValue,
	}
	for key, value := range pivotData {
		if strings.EqualFold(key, m.foreignPivotKey) || strings.EqualFold(key, m.relatedPivotKey) {
			return fmt.Errorf("pivot data cannot override key column %s", key)
		}
		if !isValidIdentifier(key) {
			return fmt.Errorf("invalid pivot column identifier: %s", key)
		}
		row[key] = value
	}
	if m.timestamps {
		now := time.Now().UTC()
		row["created_at"] = now
		row["updated_at"] = now
	}

	columns := make([]string, 0, len(row))
	for column := range row {
		columns = append(columns, column)
	}
	sort.Strings(columns)
	placeholders := make([]string, len(columns))
	args := make([]any, len(columns))
	for i, column := range columns {
		placeholders[i] = m.placeholder(i + 1)
		args[i] = row[column]
	}

	sql := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", m.pivotTable, strings.Join(columns, ", "), strings.Join(placeholders, ", "))
	if _, err := m.Query().Exec(sql, args...); err != nil {
		return fmt.Errorf("failed to attach many-to-many value: %w", err)
	}
	return nil
}

func (m *ManyToMany) relatedIDs(localKeyValue any) ([]any, error) {
	if err := m.validatePivotIdentifiers(); err != nil {
		return nil, err
	}
	sql := fmt.Sprintf("SELECT %s FROM %s WHERE %s = %s", m.relatedPivotKey, m.pivotTable, m.foreignPivotKey, m.placeholder(1))
	var rows []map[string]any
	if err := m.Query().Raw(sql, localKeyValue).Scan(&rows); err != nil {
		return nil, fmt.Errorf("failed to load many-to-many pivot keys: %w", err)
	}
	ids := make([]any, 0, len(rows))
	for _, row := range rows {
		for _, value := range row {
			ids = append(ids, normalizeKeyValue(value))
		}
	}
	return ids, nil
}

func (m *ManyToMany) pivotRowExists(localKeyValue, relatedKeyValue any) (bool, error) {
	count, err := m.countPivotRows(localKeyValue, relatedKeyValue)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (m *ManyToMany) countPivotRows(localKeyValue any, relatedKeyValue any) (int64, error) {
	if err := m.validatePivotIdentifiers(); err != nil {
		return 0, err
	}
	sql := fmt.Sprintf("SELECT COUNT(*) AS aggregate_value FROM %s WHERE %s = %s", m.pivotTable, m.foreignPivotKey, m.placeholder(1))
	args := []any{localKeyValue}
	if relatedKeyValue != nil {
		sql += fmt.Sprintf(" AND %s = %s", m.relatedPivotKey, m.placeholder(2))
		args = append(args, relatedKeyValue)
	}
	var rows []map[string]any
	if err := m.Query().Raw(sql, args...).Scan(&rows); err != nil {
		return 0, fmt.Errorf("failed to count many-to-many pivot rows: %w", err)
	}
	if len(rows) == 0 {
		return 0, nil
	}
	for _, value := range rows[0] {
		return numericValueToInt64(value)
	}
	return 0, nil
}

func numericValueToInt64(value any) (int64, error) {
	value = normalizeKeyValue(value)
	v := reflect.ValueOf(value)
	if !v.IsValid() {
		return 0, fmt.Errorf("count value is nil")
	}
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(v.Uint()), nil
	case reflect.Float32, reflect.Float64:
		return int64(v.Float()), nil
	case reflect.String:
		return strconv.ParseInt(v.String(), 10, 64)
	}
	return 0, fmt.Errorf("unsupported count value type %T", value)
}

func (m *ManyToMany) pivotTableExists() (bool, error) {
	sql := fmt.Sprintf("SELECT %s FROM %s WHERE 1 = 0", m.foreignPivotKey, m.pivotTable)
	var rows []map[string]any
	if err := m.Query().Raw(sql).Scan(&rows); err != nil {
		return false, err
	}
	return true, nil
}

func (m *ManyToMany) sqlKeyType(model any, key string, dialect string) (string, error) {
	v := reflect.ValueOf(model)
	if !v.IsValid() {
		return "", fmt.Errorf("key model is nil")
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			t := v.Type().Elem()
			if t.Kind() == reflect.Struct {
				v = reflect.New(t).Elem()
			}
		} else {
			v = v.Elem()
		}
	}
	if v.Kind() != reflect.Struct {
		return "", fmt.Errorf("key model is not a struct")
	}
	field, _ := getFieldByTagOrNameForDialect(v, key, dialect)
	if !field.IsValid() {
		return "", fmt.Errorf("key field %s not found for pivot table creation", key)
	}
	t := field.Type()
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if dialect == "oracle" {
			return "NUMBER(19)", nil
		}
		return "BIGINT", nil
	case reflect.String:
		if dialect == "oracle" {
			return "VARCHAR2(255)", nil
		}
		return "VARCHAR(255)", nil
	}
	return "", fmt.Errorf("unsupported key type %s for pivot table creation", t)
}

func isSafeColumnType(columnType string) bool {
	return safePivotColumnType.MatchString(columnType)
}

func (m *ManyToMany) validatePivotIdentifiers() error {
	for label, identifier := range map[string]string{
		"pivot table":       m.pivotTable,
		"foreign pivot key": m.foreignPivotKey,
		"related pivot key": m.relatedPivotKey,
	} {
		if !isValidIdentifier(identifier) {
			return fmt.Errorf("invalid %s identifier: %s", label, identifier)
		}
	}
	return nil
}

func (m *ManyToMany) dialect() (dialect string) {
	defer func() {
		if recover() != nil {
			dialect = ""
		}
	}()
	return string(m.Query().Driver())
}

func (m *ManyToMany) placeholder(n int) string {
	return neatdriver.GetPlaceholderFunc(m.dialect())(n)
}
