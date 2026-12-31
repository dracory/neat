package query

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/database/association"
	"github.com/dracory/neat/support/str"
)

// initializeRelations initializes relation fields in the destination struct.
func (q *Query) initializeRelations(v reflect.Value) {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		// Handle slices by iterating over each element
		if v.Kind() == reflect.Slice {
			for i := 0; i < v.Len(); i++ {
				elem := v.Index(i)
				if elem.Kind() == reflect.Pointer {
					if elem.IsNil() {
						continue
					}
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
		relation = strings.Split(relation, ".")[0]
		field, err := relationFieldByName(v, relation)
		if err != nil {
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
	_ = field
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return fmt.Errorf("parent model is nil for has-many relation %s", relation)
		}
		v = v.Elem()
	}
	node := &relationNode{name: relation, path: relation, children: make(map[string]*relationNode)}
	return q.loadHasManyBatchInternal([]reflect.Value{v}, node, conn, false)
}

// loadHasOneRelation loads a has-one relationship (pointer field).
func (q *Query) loadHasOneRelation(v reflect.Value, field reflect.Value, relation string, conn rowsQuerier) error {
	_ = field
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return fmt.Errorf("parent model is nil for relation %s", relation)
		}
		v = v.Elem()
	}
	node := &relationNode{name: relation, path: relation, children: make(map[string]*relationNode)}
	return q.loadPointerRelationBatch([]reflect.Value{v}, node, conn)
}

// loadRelationsWithConn loads relations using a specific connection.
func (q *Query) loadRelationsWithConn(v reflect.Value, conn rowsQuerier) error {
	return q.loadRelationTreeWithConn(v, conn)
}

// With specifies relations to eager load.
func (q *Query) With(query string, args ...any) orm.Query {
	newQuery := q.Clone().(*Query)
	relations := []string{query}
	var constraint func(orm.Query) orm.Query

	for _, arg := range args {
		switch value := arg.(type) {
		case string:
			relations = append(relations, value)
		case func(orm.Query) orm.Query:
			constraint = value
		}
	}

	for _, relation := range relations {
		if strings.TrimSpace(relation) == "" {
			newQuery.buildError = fmt.Errorf("relation name cannot be empty")
			continue
		}
		newQuery.withRelations = append(newQuery.withRelations, relation)
	}

	// A constraint callback applies to the relation named by the first argument.
	// Additional string arguments are independent relations and have no constraint.
	if constraint != nil {
		if newQuery.relationConstraints == nil {
			newQuery.relationConstraints = make(map[string]func(orm.Query) orm.Query)
		}
		newQuery.relationConstraints[query] = constraint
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
	for _, relation := range relations {
		filtered := newQuery.withRelations[:0]
		for _, existing := range newQuery.withRelations {
			if existing == relation || strings.HasPrefix(existing, relation+".") {
				continue
			}
			filtered = append(filtered, existing)
		}
		newQuery.withRelations = filtered
		if newQuery.relationConstraints != nil {
			delete(newQuery.relationConstraints, relation)
			for key := range newQuery.relationConstraints {
				if strings.HasPrefix(key, relation+".") {
					delete(newQuery.relationConstraints, key)
				}
			}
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
