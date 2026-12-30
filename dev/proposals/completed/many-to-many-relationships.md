# ManyToMany Relationships

**Date**: June 1, 2026
**Last Reviewed**: December 30, 2026
**Status**: Completed
**Priority**: High
**Impact**: High
**Effort**: High
**ROI**: High

## Description

Add support for many-to-many relationships with pivot tables.

## Rationale

- Previously missing from Neat (GORM has it)
- Critical for many real-world applications (e.g., user roles, tags, categories)
- Common requirement in most applications

## Implementation Plan

1. Add a `ManyToMany` association type alongside `BelongsTo`, `HasMany`, `HasOne`, and the polymorphic associations.
2. Parse declarative relation metadata from `neat:"many_to_many:<pivot_table>"` struct tags, with optional key and timestamp settings.
3. Resolve tagged slice fields from `Query().Model(&model).Association("Relation")` and expose `Attach`, `Detach`, `Sync`, `Find`, `Clear`, and `Count` operations.
4. Extend eager and lazy relation loading so `With("Relation")` and `Load(..., "Relation")` resolve through the pivot table.
5. Add pivot-table creation and custom pivot-column support without requiring handwritten DDL for conventional integer or string keys.
6. Cover default integer keys, custom string keys, duplicate handling, synchronization, pivot metadata, pivot-table creation, and eager loading with SQLite-backed tests.

## Implemented API

```go
type User struct {
    ID    uint   `db:"id"`
    Name  string `db:"name"`
    Roles []Role `db:"-" neat:"many_to_many:user_roles"`
}

type Role struct {
    ID   uint   `db:"id"`
    Name string `db:"name"`
}

assoc := db.Query().Model(&user).Association("Roles")

err := assoc.Attach(roleID)
err = assoc.Detach(roleID)
err = assoc.Sync([]uint{roleID1, roleID2})

var roles []Role
err = assoc.Find(&roles)
count := assoc.Count()
err = assoc.Clear()

var users []User
err = db.Query().Model(&User{}).With("Roles").Find(&users)
```

`Append`, `Delete`, and `Replace` are aliases for `Attach`, `Detach`, and `Sync`, preserving the existing association interface vocabulary.

## Tag Configuration

The minimal tag is:

```go
Roles []Role `db:"-" neat:"many_to_many:user_roles"`
```

Optional semicolon-delimited settings override the conventional keys:

```go
Groups []Group `db:"-" neat:"many_to_many:account_groups;foreignPivotKey:account_uuid;relatedPivotKey:group_uuid;localKey:uuid;relatedKey:uuid;timestamps:true"`
```

Defaults are:

- `localKey`: `id`
- `relatedKey`: `id`
- `foreignPivotKey`: `<parent_type>_id` (for example, `user_id`)
- `relatedPivotKey`: `<related_type>_id` (for example, `role_id`)
- pivot table: `<parent_type>_<related_type_plural>` when omitted from constructor configuration (for example, `user_roles`)

The `many2many:` prefix is also accepted for familiarity with other ORMs.

## Pivot Data and Schema

`EnsurePivotTable` creates a pivot table with a composite primary key and optional timestamps or custom columns:

```go
manyToMany := assoc.(*association.ManyToMany)
err := manyToMany.EnsurePivotTable(
    true,
    association.PivotColumn{Name: "assigned_by", Type: "VARCHAR(100)"},
)
```

Custom pivot values can be written and read:

```go
err := assoc.AttachWithPivot(roleID, map[string]any{"assigned_by": "admin"})
rows, err := manyToMany.PivotRows()
```

When `timestamps:true` is present in the tag, or `WithPivotTimestamps()` is called, attach operations write `created_at` and `updated_at` pivot columns.

## Implemented

- `database/association/many_to_many.go` adds the `ManyToMany` association with `Attach`, `AttachWithPivot`, `Detach`, `Sync`, `Find`, `Clear`, `Count`, `PivotRows`, and `EnsurePivotTable`.
- `database/query/query_relations.go` resolves tagged slice fields to `ManyToMany` from `Association()`.
- `database/query/query_many_to_many.go` adds pivot-aware eager and lazy loading for `With()` and `Load()` while preserving relation constraint callbacks. `Find()` now performs the same post-scan relation loading as `Get()`, so eager loading also works with the proposal's `Find(&users)` example.
- `contracts/database/orm/orm.go` exposes attach/detach/sync operations on the association contract.
- Attachments are idempotent when the pivot row already exists. `Sync` runs in a transaction and accepts either variadic IDs/models or a single slice. Model instances and scalar IDs are both accepted.
- Pivot SQL validates identifiers, binds all values, and uses dialect-aware placeholders. Key comparison normalizes numeric driver types so SQLite `int64` values synchronize correctly with Go `uint` IDs.
- `inferTableName` now honors a related model's `TableName()` method before falling back to pluralized snake_case. Key resolution also recognizes all-uppercase single-word initialisms such as `UUID` when no explicit `db` tag is present.
- Relationship reads run inside the active transaction when one exists, apply the related model's soft-delete/global-scope rules, and keep optional `OR` constraints grouped inside the mandatory pivot-membership filter. `Sync` uses database key equality and serializes replacements per parent row.
- Tests cover parsing, inference, pivot operations, custom pivot metadata, generated pivot tables, custom string keys, eager loading, duplicate attachments, synchronization, detaching, and clearing.

## References

- Extracted from `dev/proposals/feature-requests.md` (item #1)
- GORM many-to-many: https://gorm.io/docs/many_to_many.html
