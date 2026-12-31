# Validation Implementation Plan

1. Add a reusable `database/validation` package that validates structs from `validate` tags.
2. Support core rules (`required`, `email`, `min`, `max`, `len`, `numeric`, `alpha`, `alphanumeric`, `url`) with user-friendly field errors.
3. Support custom rules, localized message templates, and validation groups through group-specific struct tags.
4. Add `Validate(groups ...string)` to the ORM query contract and implement it for `query.Model(&model).Validate()`.
5. Add unit coverage and a runnable example, then update proposal status/docs.
6. Run formatting, focused tests, full tests, and lint before opening a PR.
