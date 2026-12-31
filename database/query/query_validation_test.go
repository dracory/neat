package query

import (
	"context"
	"errors"
	"testing"

	"github.com/dracory/neat/database/validation"
)

type validationQueryUser struct {
	Name  string `validate:"required,min=3"`
	Email string `validate:"required,email"`
}

func TestValidateModel(t *testing.T) {
	user := validationQueryUser{Name: "Jo", Email: "invalid"}
	q := NewQuery(context.Background(), nil, nil, "", nil, nil).Model(&user)

	err := q.Validate()
	if err == nil {
		t.Fatal("expected validation error")
	}
	var validationErrors validation.Errors
	if !errors.As(err, &validationErrors) {
		t.Fatalf("expected validation.Errors, got %T", err)
	}
	if !validationErrors.Has("name") || !validationErrors.Has("email") {
		t.Fatalf("expected name and email errors, got %#v", validationErrors)
	}
}

func TestValidateModelValid(t *testing.T) {
	user := validationQueryUser{Name: "John", Email: "john@example.com"}
	q := NewQuery(context.Background(), nil, nil, "", nil, nil).Model(&user)

	if err := q.Validate(); err != nil {
		t.Fatalf("expected valid model, got %v", err)
	}
}

func TestValidateModelGroups(t *testing.T) {
	type groupUser struct {
		Name     string `validate:"required"`
		Password string `validate_create:"required,min=8"`
	}
	user := groupUser{Name: "John"}
	q := NewQuery(context.Background(), nil, nil, "", nil, nil).Model(&user)

	if err := q.Validate(); err != nil {
		t.Fatalf("ungrouped validation should pass, got %v", err)
	}
	if err := q.Validate("create"); err == nil {
		t.Fatal("expected create group validation error")
	}
}

func TestValidateWithoutModel(t *testing.T) {
	q := NewQuery(context.Background(), nil, nil, "", nil, nil)
	if err := q.Validate(); err == nil {
		t.Fatal("expected missing model error")
	}
}

func TestValidateRejectsInferredPlaceholderModel(t *testing.T) {
	var users []validationQueryUser
	q := NewQuery(context.Background(), nil, nil, "", nil, nil)
	q.inferTableFromValue(&users)

	if q.model == nil {
		t.Fatal("expected inferred placeholder model")
	}
	if q.modelExplicit {
		t.Fatal("inferred model should not be explicit")
	}
	if err := q.Validate(); err == nil {
		t.Fatal("expected inferred placeholder model to be rejected")
	}
}
