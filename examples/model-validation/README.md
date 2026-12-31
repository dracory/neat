# Model Validation

Demonstrates validating models through `db.Query().Model(&model).Validate()` using `validate` struct tags.

Run with:

```bash
go run main.go
```

Covered features:

- built-in rules such as `required`, `email`, `min`, and `max`
- validation groups with `validate_create` tags
- structured `validation.Errors` with user-friendly messages
