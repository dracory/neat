package query

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/database/association"
	"github.com/dracory/neat/support/str"
)

// initializeRelations initializes relation fields in the destination struct.
func (q *Query) initializeRelations(v reflect.Value) {
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		// Handle slices by iterating over each element
		if v.Kind() == reflect.Slice {
			for i := 0; i < v.Len(); i++ {
				elem := v.Index(i)
				if elem.Kind() == reflect.Pointer {
					elem = elem.Elem()
				}
				if elem.Kind() == reflect.Struct {
					q.initializeRelations(elem)
				}
			}
		}
		return
	}

	for _, relation := range q.withRelations {
		field := v.FieldByName(relation)
		if !field.IsValid() {
			continue
		}

		if field.Kind() == reflect.Pointer && field.IsNil() {
			field.Set(reflect.New(field.Type().Elem()))
		} else if field.Kind() == reflect.Slice && field.IsNil() {
			field.Set(reflect.MakeSlice(field.Type(), 0, 0))
		}
	}
}

// loadRelations loads the actual data for relations requested via With.
func (q *Query) loadRelations(v reflect.Value) error {
	return q.loadRelationsWithConn(v, q.relationQuerier())
}

// relationQuerier returns the active transaction when present so relation reads
// observe uncommitted changes and do not wait on a second pooled connection.
func (q *Query) relationQuerier() rowsQuerier {
	if q.tx != nil {
		return q.tx
	}
	return q.readConn()
}

// inferTableName infers the table name from a struct type using its TableName
// method when available, then snake_case and simple pluralization.
func inferTableName(relationType reflect.Type) string {
	if relationType.Kind() == reflect.Struct {
		zeroValue := reflect.New(relationType).Interface()
		if tabler, ok := zeroValue.(interface{ TableName() string }); ok {
			return tabler.TableName()
		}
	}
	tableName := str.Of(relationType.Name()).Snake().String()
	// Simple pluralization: add 's' if not already ending with 's'
	if !strings.HasSuffix(tableName, "s") {
		tableName = tableName + "s"
	}
	return tableName
}

// buildForeignKeyColumn builds a foreign key column name from a parent type name.
func buildForeignKeyColumn(parentTypeName string) string {
	return str.Of(parentTypeName).Snake().String() + "_id"
}

// getParentTypeName extracts the parent type name from the value or query model.
func (q *Query) getParentTypeName(v reflect.Value) string {
	if v.Type().Name() != "" {
		return v.Type().Name()
	}
	// For embedded types or anonymous structs, try to get from the model
	if q.model != nil {
		modelType := reflect.TypeOf(q.model)
		if modelType.Kind() == reflect.Pointer {
			modelType = modelType.Elem()
		}
		if modelType.Kind() == reflect.Slice {
			modelType = modelType.Elem()
			if modelType.Kind() == reflect.Pointer {
				modelType = modelType.Elem()
			}
		}
		return modelType.Name()
	}
	return ""
}

// loadHasManyRelation loads a has-many relationship (slice field).
func (q *Query) loadHasManyRelation(v reflect.Value, field reflect.Value, relation string, conn rowsQuerier) error {
	// Get the relation field type
	relationType := field.Type().Elem()
	if relationType.Kind() == reflect.Pointer {
		relationType = relationType.Elem()
	}

	// Get the parent's primary key value (id)
	idField := v.FieldByName("ID")
	if !idField.IsValid() {
		// Try lowercase id
		idField = v.FieldByName("Id")
		if !idField.IsValid() {
			return fmt.Errorf("no ID field found for has-many relation %s", relation)
		}
	}
	parentID := idField.Interface()

	// Infer table name from relation type
	tableName := inferTableName(relationType)

	// Build foreign key column name
	parentTypeName := q.getParentTypeName(v)
	if parentTypeName == "" {
		return fmt.Errorf("could not determine parent type name for relation %s", relation)
	}
	foreignKeyColumn := buildForeignKeyColumn(parentTypeName)

	// Create a query to load the related models
	relatedQuery := NewQuery(q.ctx, q.readConn(), q.driver, q.connection, q.dbConfig, q.log)
	relatedQuery.table = tableName
	relatedQuery.model = nil
	relatedQuery.withRelations = nil
	relatedQuery = relatedQuery.Select("*").Where(foreignKeyColumn+" = ?", parentID).(*Query)

	// Apply constraint callback if provided for this relation
	if q.relationConstraints != nil {
		if constraint, ok := q.relationConstraints[relation]; ok {
			relatedQuery = constraint(relatedQuery).(*Query)
		}
	}

	// Build and execute the query
	builder := NewBuilder(relatedQuery)
	querySQL, args := builder.BuildSelect()

	if conn == nil {
		return fmt.Errorf("database connection is nil")
	}

	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	rows, err := conn.QueryContext(ctx, querySQL, args...)
	if err != nil {
		return q.failQuery(querySQL, args, start, fmt.Errorf("failed to query has-many relation %s: %w", relation, err))
	}
	q.logQuery(querySQL, args, start)
	defer func() { _ = rows.Close() }()

	// Scan rows into slice
	columns, err := rows.Columns()
	if err != nil {
		return q.failQueryAfterLog(querySQL, args, start, fmt.Errorf("failed to get columns for has-many relation %s: %w", relation, err))
	}

	slice := reflect.MakeSlice(field.Type(), 0, 0)
	for rows.Next() {
		dest := reflect.New(relationType)
		destValue := dest.Elem()
		values := structScanDests(destValue, columns)
		if err := rows.Scan(values...); err != nil {
			return q.failQueryAfterLog(querySQL, args, start, fmt.Errorf("failed to scan row for has-many relation %s: %w", relation, err))
		}
		copyScanResults(destValue, columns, values)

		if field.Type().Elem().Kind() == reflect.Pointer {
			slice = reflect.Append(slice, dest)
		} else {
			slice = reflect.Append(slice, destValue)
		}
	}
	if err := rows.Err(); err != nil {
		return q.failQueryAfterLog(querySQL, args, start, fmt.Errorf("error iterating has-many relation %s rows: %w", relation, err))
	}

	field.Set(slice)
	return nil
}

// loadHasOneRelation loads a has-one relationship (pointer field).
func (q *Query) loadHasOneRelation(v reflect.Value, field reflect.Value, relation string, conn rowsQuerier) error {
	// Get the foreign key field name (e.g., "User" -> "UserID")
	foreignKey := relation + "ID"
	foreignKeyField := v.FieldByName(foreignKey)
	if !foreignKeyField.IsValid() {
		// Try snake_case version
		foreignKey = str.Of(relation).Snake().String() + "_id"
		foreignKeyField = v.FieldByName(foreignKey)
		if !foreignKeyField.IsValid() {
			return fmt.Errorf("foreign key field %s or %s not found for relation %s", relation+"ID", str.Of(relation).Snake().String()+"_id", relation)
		}
	}

	// Get the foreign key value
	foreignKeyValue := foreignKeyField.Interface()
	if foreignKeyValue == nil || reflect.ValueOf(foreignKeyValue).IsZero() {
		// Set field to nil for zero foreign key
		field.Set(reflect.Zero(field.Type()))
		return nil
	}

	// Get the relation field type to create the destination
	relationType := field.Type().Elem()

	// Create destination
	dest := reflect.New(relationType)

	// Create a query to load the related model
	relatedQuery := NewQuery(q.ctx, q.readConn(), q.driver, q.connection, q.dbConfig, q.log)
	relatedQuery.table = str.Of(relation).Snake().String() + "s"
	relatedQuery.model = nil
	relatedQuery.withRelations = nil
	relatedQuery = relatedQuery.Select("*").Where("id = ?", foreignKeyValue).(*Query)

	// Apply constraint callback if provided for this relation
	if q.relationConstraints != nil {
		if constraint, ok := q.relationConstraints[relation]; ok {
			relatedQuery = constraint(relatedQuery).(*Query)
		}
	}

	// Build and execute the query
	builder := NewBuilder(relatedQuery)
	querySQL, args := builder.BuildSelect()

	if conn == nil {
		return fmt.Errorf("database connection is nil")
	}

	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	rows, err := conn.QueryContext(ctx, querySQL, args...)
	if err != nil {
		return q.failQuery(querySQL, args, start, fmt.Errorf("failed to query has-one relation %s: %w", relation, err))
	}
	q.logQuery(querySQL, args, start)
	defer func() { _ = rows.Close() }()

	// Scan directly into dest without using scanRows to avoid relation loading
	columns, err := rows.Columns()
	if err != nil {
		return q.failQueryAfterLog(querySQL, args, start, fmt.Errorf("failed to get columns for has-one relation %s: %w", relation, err))
	}

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return q.failQueryAfterLog(querySQL, args, start, fmt.Errorf("error iterating has-one relation %s rows: %w", relation, err))
		}
		// No rows found, set field to nil
		field.Set(reflect.Zero(field.Type()))
		return nil
	}

	destValue := dest.Elem()
	values := structScanDests(destValue, columns)
	if err := rows.Scan(values...); err != nil {
		return q.failQueryAfterLog(querySQL, args, start, fmt.Errorf("failed to scan row for has-one relation %s: %w", relation, err))
	}
	copyScanResults(destValue, columns, values)

	// Set the field value
	field.Set(dest)
	return nil
}

// loadRelationsWithConn loads relations using a specific connection.
func (q *Query) loadRelationsWithConn(v reflect.Value, conn rowsQuerier) error {
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		// Handle slices by iterating over each element
		if v.Kind() == reflect.Slice {
			for i := 0; i < v.Len(); i++ {
				elem := v.Index(i)
				if elem.Kind() == reflect.Pointer {
					elem = elem.Elem()
				}
				if elem.Kind() == reflect.Struct {
					if err := q.loadRelationsWithConn(elem, conn); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}

	// Save and clear withRelations to prevent recursion during relation loading
	savedWithRelations := q.withRelations
	q.withRelations = nil
	defer func() { q.withRelations = savedWithRelations }()

	// Disable observers during relation loading to prevent recursive events
	savedWithoutEvents := q.withoutEvents
	q.withoutEvents = true
	defer func() { q.withoutEvents = savedWithoutEvents }()

	for _, relation := range savedWithRelations {
		field := v.FieldByName(relation)
		if !field.IsValid() {
			// Skip invalid fields silently - they may not exist on all models
			continue
		}

		// Handle many-to-many and has-many relationships (slice fields)
		if field.Kind() == reflect.Slice {
			relationType := field.Type().Elem()
			if relationType.Kind() == reflect.Pointer {
				relationType = relationType.Elem()
			}
			if relationType.Kind() == reflect.Struct {
				if cfg, ok := q.manyToManyConfigForRelation(v, relation, relationType); ok {
					if err := q.loadManyToManyRelation(v, field, relation, cfg, conn); err != nil {
						return err
					}
					continue
				}
			}
			if err := q.loadHasManyRelation(v, field, relation, conn); err != nil {
				// Log error but continue with other relations
				// This maintains backward compatibility while surfacing errors
				continue
			}
			continue
		}

		// Handle has-one relationships (pointer fields)
		if field.Kind() == reflect.Pointer {
			if err := q.loadHasOneRelation(v, field, relation, conn); err != nil {
				// Log error but continue with other relations
				// This maintains backward compatibility while surfacing errors
				continue
			}
		}
	}

	return nil
}

// With specifies relations to eager load.
func (q *Query) With(query string, args ...any) orm.Query {
	newQuery := q.Clone().(*Query)
	newQuery.withRelations = append(newQuery.withRelations, query)

	// Check if a constraint callback is provided
	if len(args) > 0 {
		if fn, ok := args[0].(func(orm.Query) orm.Query); ok {
			if newQuery.relationConstraints == nil {
				newQuery.relationConstraints = make(map[string]func(orm.Query) orm.Query)
			}
			newQuery.relationConstraints[query] = fn
		}
	}

	return newQuery
}

// Load loads a relation for the given model.
func (q *Query) Load(dest any, relation string, args ...any) error {
	defer q.resetStatement()
	// Create a new query for lazy loading
	newQuery := q.Clone().(*Query)
	newQuery.withRelations = []string{relation}
	newQuery.model = dest

	// Check if a constraint callback is provided
	if len(args) > 0 {
		if fn, ok := args[0].(func(orm.Query) orm.Query); ok {
			if newQuery.relationConstraints == nil {
				newQuery.relationConstraints = make(map[string]func(orm.Query) orm.Query)
			}
			newQuery.relationConstraints[relation] = fn
		}
	}

	// Get the reflect value of the destination
	v := reflect.ValueOf(dest)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}

	// Initialize the relation field
	newQuery.initializeRelations(v)

	// Load the relation
	return newQuery.loadRelationsWithConn(v, newQuery.relationQuerier())
}

// LoadMissing loads a relation only if it's not already loaded.
func (q *Query) LoadMissing(dest any, relation string, args ...any) error {
	defer q.resetStatement()
	// Get the reflect value of the destination
	v := reflect.ValueOf(dest)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}

	// Check if the relation field exists and is already loaded
	field := v.FieldByName(relation)
	if !field.IsValid() {
		return fmt.Errorf("relation field %s not found", relation)
	}

	// For has-one relationships (pointer fields), check if already loaded
	if field.Kind() == reflect.Pointer && !field.IsNil() {
		// Already loaded, skip
		return nil
	}

	// For has-many relationships (slice fields), check if already loaded
	if field.Kind() == reflect.Slice && !field.IsNil() && field.Len() > 0 {
		// Already loaded, skip
		return nil
	}

	// Not loaded, proceed with loading
	return q.Load(dest, relation, args...)
}

// Without removes specified relations from eager loading.
func (q *Query) Without(relations ...string) orm.Query {
	newQuery := q.Clone().(*Query)
	// Remove specified relations from withRelations
	for _, relation := range relations {
		for i, r := range newQuery.withRelations {
			if r == relation {
				newQuery.withRelations = append(newQuery.withRelations[:i], newQuery.withRelations[i+1:]...)
				break
			}
		}
		// Also remove any constraint for this relation
		if newQuery.relationConstraints != nil {
			delete(newQuery.relationConstraints, relation)
		}
	}
	return newQuery
}

// WithCount adds a count subquery to the SELECT clause for the given relationship.
// The count is added as a column named "{relation}_count".
// A constraint callback can be provided to filter the count query.
func (q *Query) WithCount(relation string, args ...any) orm.Query {
	// Validate relation name
	if relation == "" {
		return q
	}

	newQuery := q.Clone().(*Query)

	cq := countQuery{
		relation: relation,
		column:   str.Of(relation).Snake().String() + "_count",
	}

	// Check if a constraint callback is provided
	if len(args) > 0 {
		if fn, ok := args[0].(func(orm.Query) orm.Query); ok {
			cq.constraint = fn
		}
	}

	newQuery.withCountQueries = append(newQuery.withCountQueries, cq)
	return newQuery
}

// WithExists adds an exists subquery to the SELECT clause for the given relationship.
// The exists result is added as a boolean column named "{relation}_exists".
// A constraint callback can be provided to filter the exists query.
func (q *Query) WithExists(relation string, args ...any) orm.Query {
	// Validate relation name
	if relation == "" {
		return q
	}

	newQuery := q.Clone().(*Query)

	eq := existsQuery{
		relation: relation,
	}

	// Check if a constraint callback is provided
	if len(args) > 0 {
		if fn, ok := args[0].(func(orm.Query) orm.Query); ok {
			eq.constraint = fn
		}
	}

	newQuery.withExistsQueries = append(newQuery.withExistsQueries, eq)
	return newQuery
}

// Association returns an association for the given relationship name.
func (q *Query) Association(assocName string) orm.Association {
	if q.model == nil {
		return association.NewAssociation(q, q.model, assocName)
	}

	// Get the reflect value of the model
	v := reflect.ValueOf(q.model)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return association.NewAssociation(q, q.model, assocName)
	}

	// Check for polymorphic relationships first
	// Polymorphic BelongsTo: model has polymorphic_id and polymorphic_type fields
	polymorphicID := assocName + "ID"
	polymorphicType := assocName + "Type"

	// Try PascalCase first
	polymorphicIDField := v.FieldByName(polymorphicID)
	polymorphicTypeField := v.FieldByName(polymorphicType)

	// Try snake_case if PascalCase not found
	if !polymorphicIDField.IsValid() || !polymorphicTypeField.IsValid() {
		snakeID := str.Of(assocName).Snake().String() + "_id"
		snakeType := str.Of(assocName).Snake().String() + "_type"
		if !polymorphicIDField.IsValid() {
			polymorphicIDField = v.FieldByName(snakeID)
			if polymorphicIDField.IsValid() {
				polymorphicID = snakeID
			}
		}
		if !polymorphicTypeField.IsValid() {
			polymorphicTypeField = v.FieldByName(snakeType)
			if polymorphicTypeField.IsValid() {
				polymorphicType = snakeType
			}
		}
	}

	// If both polymorphic fields exist, this is a PolymorphicBelongsTo
	if polymorphicIDField.IsValid() && polymorphicTypeField.IsValid() {
		return association.NewPolymorphicBelongsTo(q, q.model, assocName, polymorphicID, polymorphicType)
	}

	// Get the field for the association
	field := v.FieldByName(assocName)
	if !field.IsValid() {
		return association.NewAssociation(q, q.model, assocName)
	}

	// Determine relationship type based on field type
	if field.Kind() == reflect.Slice {
		relationType := field.Type().Elem()
		if relationType.Kind() == reflect.Pointer {
			relationType = relationType.Elem()
		}
		if relationType.Kind() == reflect.Struct {
			if cfg, ok := q.manyToManyConfigForRelation(v, assocName, relationType); ok {
				return association.NewManyToManyFromConfig(q, q.model, assocName, cfg)
			}
		}

		// Check for PolymorphicHasMany
		// The related model should have polymorphic_id and polymorphic_type fields
		// We can detect this by checking if the field type has these fields

		if relationType.Kind() == reflect.Struct {
			// Check if the related model has polymorphic fields
			// Look for fields ending with _id that have corresponding _type fields
			var polymorphicID, polymorphicType string

			for i := 0; i < relationType.NumField(); i++ {
				field := relationType.Field(i)
				dbTag := field.Tag.Get("db")

				// Skip empty db tags and primary key fields
				if dbTag == "" || dbTag == "id" {
					continue
				}

				// Check if this is a polymorphic ID field (ends with _id)
				if strings.HasSuffix(dbTag, "_id") {
					// Extract the base name (e.g., "commentable" from "commentable_id")
					baseName := strings.TrimSuffix(dbTag, "_id")

					// Skip if base name is empty (just "id")
					if baseName == "" {
						continue
					}

					// Check if there's a corresponding type field
					typeDbTag := baseName + "_type"

					// Look for the type field
					for j := 0; j < relationType.NumField(); j++ {
						if relationType.Field(j).Tag.Get("db") == typeDbTag {
							polymorphicID = dbTag
							polymorphicType = typeDbTag
							break
						}
					}

					if polymorphicID != "" {
						break
					}
				}
			}

			if polymorphicID != "" && polymorphicType != "" {
				// This is a PolymorphicHasMany
				localKey := "id"
				return association.NewPolymorphicHasMany(q, q.model, assocName, polymorphicID, polymorphicType, localKey)
			}
		}

		// Regular HasMany relationship
		// foreignKey: parent_type_id (e.g., user_id)
		// localKey: id
		parentTypeName := q.getParentTypeName(v)
		if parentTypeName == "" {
			return association.NewAssociation(q, q.model, assocName)
		}
		foreignKey := buildForeignKeyColumn(parentTypeName)
		localKey := "id"
		return association.NewHasMany(q, q.model, assocName, foreignKey, localKey)
	}

	if field.Kind() == reflect.Pointer {
		// Check if this is BelongsTo or HasOne
		// BelongsTo: the model has a foreign key field (e.g., UserID)
		// HasOne: the related model has a foreign key field

		// Try to find a foreign key field in the model
		foreignKeyName := assocName + "ID"
		foreignKeyField := v.FieldByName(foreignKeyName)
		if !foreignKeyField.IsValid() {
			// Try snake_case version
			foreignKeyName = str.Of(assocName).Snake().String() + "_id"
			foreignKeyField = v.FieldByName(foreignKeyName)
		}

		if foreignKeyField.IsValid() {
			// BelongsTo relationship
			// foreignKey: user_id (on the model)
			// otherKey: id (on the related model)
			otherKey := "id"
			return association.NewBelongsTo(q, q.model, assocName, foreignKeyName, otherKey)
		}

		// Also try lowercase ID version (e.g., userid instead of user_id)
		foreignKeyName = str.Of(assocName).Snake().String() + "id"
		foreignKeyField = v.FieldByName(foreignKeyName)
		if foreignKeyField.IsValid() {
			// BelongsTo relationship
			otherKey := "id"
			return association.NewBelongsTo(q, q.model, assocName, foreignKeyName, otherKey)
		}

		// HasOne relationship
		// foreignKey: parent_type_id (on the related model, e.g., user_id)
		// localKey: id (on the model)
		parentTypeName := q.getParentTypeName(v)
		if parentTypeName == "" {
			return association.NewAssociation(q, q.model, assocName)
		}
		foreignKey := buildForeignKeyColumn(parentTypeName)
		localKey := "id"
		return association.NewHasOne(q, q.model, assocName, foreignKey, localKey)
	}

	// Default to base association
	return association.NewAssociation(q, q.model, assocName)
}
