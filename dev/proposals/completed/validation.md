# Validation

**Date**: June 1, 2026
**Last Reviewed**: November 29, 2026
**Status**: Completed
**Priority**: Medium
**Impact**: High
**Effort**: Medium
**ROI**: High

## Description

Add built-in model validation.

## Rationale

- Data integrity at model level
- Consistent validation logic
- User-friendly error messages

## Proposed API

```go
type User struct {
    ID    uint
    Name  string `validate:"required,min=3,max=50"`
    Email string `validate:"required,email"`
    Age   int    `validate:"min=18,max=120"`
}

user := User{Name: "John", Email: "invalid"}
if err := db.Query().Model(&user).Validate(); err != nil {
    // Validation errors
}
```


## Implemented

- `db.Query().Model(&model).Validate()` validates the configured model without executing SQL.
- `database/validation` validates structs using `validate` struct tags and returns structured `validation.Errors` / `FieldError` values with user-friendly messages. It uses the pre-existing validation error constants for invalid data and duplicate rule registration.
- Built-in rules include `required`, `email`, `url`, `min`, `max`, `len`, `numeric`, `alpha`, `alphanumeric`, and `omitempty`.
- Validation groups are supported with group-specific tags such as `validate_create:"required,min=8"`.
- Custom rules can be registered globally or on an isolated validator instance.
- Message templates can be localized and support `{field}` and `{param}` placeholders.
- Models can implement `Validate() error` for custom validation after tag validation passes.
- Field names prefer `db`, `neat`, or `gorm:"column:..."` names, then JSON tag names, then snake_case Go field names; nested structs are validated recursively.
- Added unit coverage, a runnable `examples/model-validation` example, README documentation, and `docs/validation.html`.

## Original Implementation Details

- Struct tag validation
- Custom validation rules
- Localization support
- Validation groups

## Review Notes (November 29, 2026)

- Confirmed unimplemented: no `validate` struct tags in model code, no `Validate()` model API, no validation library dependency in `go.mod`, no validation example in `examples/`.
- The only exported `Validate()` methods are connection/db config validation (`database/db/config_builder.go`) — unrelated to model validation.
- `errors/list.go` already defines validation error constants (`ValidationDataInvalidType`, `ValidationDuplicateFilter`, `ValidationDuplicateRule`, `ValidationEmptyData`, `ValidationEmptyRules`), but nothing references them — they anticipate this feature.

## References

- Extracted from `dev/proposals/feature-requests.md` (item #17)
