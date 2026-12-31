package main

import (
	"errors"
	"fmt"
	"log"

	"github.com/dracory/neat"
	"github.com/dracory/neat/database/validation"
)

// User demonstrates model validation rules in struct tags.
type User struct {
	ID       uint
	Name     string `validate:"required,min=3,max=50" json:"name"`
	Email    string `validate:"required,email" json:"email"`
	Age      int    `validate:"min=18,max=120" json:"age"`
	Password string `validate_create:"required,min=8" json:"password"`
}

func (User) TableName() string {
	return "users"
}

func main() {
	if err := RunExample("sqlite://:memory:"); err != nil {
		log.Fatalf("Example failed: %v", err)
	}
}

// RunExample demonstrates basic, grouped, and structured validation.
func RunExample(dsn string) error {
	db, err := neat.NewFromDSN(dsn)
	if err != nil {
		return fmt.Errorf("failed to connect to database: %w", err)
	}
	defer func() { _ = db.Close() }()

	user := &User{Name: "Jo", Email: "invalid", Age: 12}
	if err := db.Query().Model(user).Validate(); err != nil {
		var validationErrors validation.Errors
		if errors.As(err, &validationErrors) {
			fmt.Println("Validation errors:")
			for _, fieldError := range validationErrors {
				fmt.Printf("- %s\n", fieldError.Message)
			}
		}
	}

	user.Name = "John Doe"
	user.Email = "john@example.com"
	user.Age = 30
	if err := db.Query().Model(user).Validate(); err != nil {
		return fmt.Errorf("unexpected validation failure: %w", err)
	}
	fmt.Println("Base validation passed")

	if err := db.Query().Model(user).Validate("create"); err != nil {
		fmt.Printf("Create-group validation failed as expected: %v\n", err)
	}

	user.Password = "correct-horse"
	if err := db.Query().Model(user).Validate("create"); err != nil {
		return fmt.Errorf("unexpected create-group validation failure: %w", err)
	}
	fmt.Println("Create-group validation passed")

	return nil
}
