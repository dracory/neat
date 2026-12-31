package validation

import "strings"

// FieldError describes one failed validation rule.
type FieldError struct {
	Field   string
	Rule    string
	Param   string
	Message string
	Err     error
}

// Error returns the user-facing validation message.
func (e FieldError) Error() string {
	return e.Message
}

// Unwrap returns an underlying custom validation error, when present.
func (e FieldError) Unwrap() error {
	return e.Err
}

// Errors is the collection returned when validation fails.
type Errors []FieldError

// Error returns all validation messages in a stable, readable form.
func (e Errors) Error() string {
	messages := make([]string, 0, len(e))
	for _, fieldError := range e {
		messages = append(messages, fieldError.Message)
	}
	return "validation failed: " + strings.Join(messages, "; ")
}

// Unwrap returns the field errors for errors.Is and errors.As.
func (e Errors) Unwrap() []error {
	unwrapped := make([]error, 0, len(e))
	for _, fieldError := range e {
		unwrapped = append(unwrapped, fieldError)
	}
	return unwrapped
}

// For returns all errors for a field.
func (e Errors) For(field string) []FieldError {
	matches := make([]FieldError, 0)
	for _, fieldError := range e {
		if fieldError.Field == field {
			matches = append(matches, fieldError)
		}
	}
	return matches
}

// Has reports whether a field has at least one validation error.
func (e Errors) Has(field string) bool {
	return len(e.For(field)) > 0
}
