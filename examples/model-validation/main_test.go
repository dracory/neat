package main_test

import (
	"testing"

	mainpkg "github.com/dracory/neat/examples/model-validation"
)

func TestRunExample(t *testing.T) {
	if err := mainpkg.RunExample("sqlite://:memory:"); err != nil {
		t.Fatalf("RunExample failed: %v", err)
	}
}
