package validation

import (
	"errors"
	"strings"
	"testing"
	"time"
)

type validatedUser struct {
	Name     string `validate:"required,min=3,max=50" json:"name"`
	Email    string `validate:"required,email" json:"email"`
	Age      int    `validate:"min=18,max=120" json:"age"`
	Password string `validate_create:"required,min=8" json:"password"`
	Nickname string `validate:"omitempty,alpha" json:"nickname"`
}

func validationErrors(t *testing.T, err error) Errors {
	t.Helper()
	if err == nil {
		t.Fatal("expected validation error")
	}
	var result Errors
	if !errors.As(err, &result) {
		t.Fatalf("expected Errors, got %T: %v", err, err)
	}
	return result
}

func TestValidateStructTags(t *testing.T) {
	user := validatedUser{Name: "Jo", Email: "invalid", Age: 12}
	errs := validationErrors(t, Validate(&user))

	if !errs.Has("name") {
		t.Fatalf("expected name error in %#v", errs)
	}
	if !errs.Has("email") {
		t.Fatalf("expected email error in %#v", errs)
	}
	if !errs.Has("age") {
		t.Fatalf("expected age error in %#v", errs)
	}
	if errs.Has("password") {
		t.Fatalf("grouped password rule should not run without group: %#v", errs)
	}
	if strings.Contains(Validate(&user).Error(), "password") {
		t.Fatalf("unexpected password message: %v", Validate(&user))
	}
}

func TestValidateValidModel(t *testing.T) {
	user := validatedUser{Name: "John", Email: "john@example.com", Age: 30}
	if err := Validate(&user); err != nil {
		t.Fatalf("expected valid model, got %v", err)
	}
}

func TestValidateGroup(t *testing.T) {
	user := validatedUser{Name: "John", Email: "john@example.com", Age: 30}
	errs := validationErrors(t, Validate(&user, "create"))
	if !errs.Has("password") {
		t.Fatalf("expected password error in %#v", errs)
	}

	user.Password = "long-enough"
	if err := Validate(&user, "create"); err != nil {
		t.Fatalf("expected valid create group, got %v", err)
	}
}

func TestValidateOmitEmpty(t *testing.T) {
	user := validatedUser{Name: "John", Email: "john@example.com", Age: 30, Nickname: "abc123"}
	errs := validationErrors(t, Validate(&user))
	if !errs.Has("nickname") {
		t.Fatalf("expected nickname error in %#v", errs)
	}

	user.Nickname = ""
	if err := Validate(&user); err != nil {
		t.Fatalf("expected empty nickname to be omitted, got %v", err)
	}
}

func TestRegisterRuleAndTranslations(t *testing.T) {
	validator := New()
	if err := validator.RegisterRule("starts_with_x", func(value any, _ string) bool {
		text, ok := value.(string)
		return ok && strings.HasPrefix(text, "x")
	}); err != nil {
		t.Fatalf("RegisterRule failed: %v", err)
	}
	validator.RegisterTranslations("en", map[string]string{
		"starts_with_x": "{field} must start with x",
	})

	type input struct {
		Code string `validate:"starts_with_x"`
	}
	errs := validationErrors(t, validator.Validate(&input{Code: "abc"}))
	if got := errs[0].Message; got != "code must start with x" {
		t.Fatalf("unexpected custom message %q", got)
	}
	if err := validator.Validate(&input{Code: "xabc"}); err != nil {
		t.Fatalf("expected custom rule to pass, got %v", err)
	}
}

func TestLocaleFallbackAndCustomLocale(t *testing.T) {
	validator := New()
	validator.RegisterTranslations("fr", map[string]string{"required": "{field} est obligatoire"})
	validator.SetLocale("fr")

	type input struct {
		Name string `validate:"required"`
	}
	errs := validationErrors(t, validator.Validate(&input{}))
	if got := errs[0].Message; got != "name est obligatoire" {
		t.Fatalf("unexpected localized message %q", got)
	}
}

type selfValidatingModel struct {
	Name string `validate:"required"`
}

func (m *selfValidatingModel) Validate() error {
	if m.Name == "reserved" {
		return errors.New("name is reserved")
	}
	return nil
}

func TestSelfValidator(t *testing.T) {
	model := &selfValidatingModel{Name: "reserved"}
	errs := validationErrors(t, Validate(model))
	if len(errs) != 1 || errs[0].Rule != "custom" {
		t.Fatalf("expected custom error, got %#v", errs)
	}
}

func TestValidateRejectsInvalidData(t *testing.T) {
	if err := Validate(nil); err == nil {
		t.Fatal("expected nil data error")
	}
	if err := Validate(map[string]string{}); err == nil {
		t.Fatal("expected non-struct data error")
	}
}

func TestNestedStructValidation(t *testing.T) {
	type profile struct {
		DisplayName string `validate:"required"`
	}
	type input struct {
		Profile profile
	}
	errs := validationErrors(t, Validate(&input{}))
	if !errs.Has("profile.display_name") {
		t.Fatalf("expected nested field error, got %#v", errs)
	}
}

func TestNestedValidationDoesNotRecurseForever(t *testing.T) {
	type node struct {
		Name string `validate:"required"`
		Next *node
	}
	root := &node{Name: "root"}
	root.Next = root

	if err := Validate(root); err != nil {
		t.Fatalf("expected cyclic valid model to finish validation, got %v", err)
	}
}

func TestStringMinMeasuresLengthNotNumericValue(t *testing.T) {
	type input struct {
		Code string `validate:"min=3"`
	}
	errs := validationErrors(t, Validate(&input{Code: "20"}))
	if !errs.Has("code") {
		t.Fatalf("expected code length error, got %#v", errs)
	}
}

func TestFieldLabelPrefersDatabaseTags(t *testing.T) {
	type input struct {
		Name string `db:"display_name" validate:"required"`
	}
	errs := validationErrors(t, Validate(&input{}))
	if !errs.Has("display_name") {
		t.Fatalf("expected database tag field name, got %#v", errs)
	}
}

func TestStringRulesSupportPointers(t *testing.T) {
	email := "john@example.com"
	type input struct {
		Email *string `validate:"required,email"`
	}
	if err := Validate(&input{Email: &email}); err != nil {
		t.Fatalf("expected pointer email to pass, got %v", err)
	}
}

func TestErrorsUnwrapsFieldErrors(t *testing.T) {
	model := &selfValidatingModel{Name: "reserved"}
	err := Validate(model)
	var fieldError FieldError
	if !errors.As(err, &fieldError) {
		t.Fatalf("expected FieldError in unwrap chain: %T", err)
	}
	if fieldError.Rule != "custom" {
		t.Fatalf("unexpected field error: %#v", fieldError)
	}
}

func TestInterfaceBackedCycleDoesNotRecurseForever(t *testing.T) {
	type node struct {
		Name string `validate:"required"`
		Next any
	}
	root := &node{Name: "root"}
	root.Next = root

	if err := Validate(root); err != nil {
		t.Fatalf("expected interface-backed cyclic valid model to finish validation, got %v", err)
	}
}

func TestOmitEmptyDoesNotSuppressRequiredGroup(t *testing.T) {
	type input struct {
		Password string `validate:"omitempty,min=8" validate_create:"required,min=8"`
	}

	if err := Validate(&input{}); err != nil {
		t.Fatalf("expected base validation to omit empty password, got %v", err)
	}
	errs := validationErrors(t, Validate(&input{}, "create"))
	if !errs.Has("password") {
		t.Fatalf("expected create-group password error, got %#v", errs)
	}
}

func TestOmitEmptyInGroupDoesNotSuppressBaseRequired(t *testing.T) {
	type input struct {
		Name string `validate:"required" validate_update:"omitempty,min=3"`
	}

	errs := validationErrors(t, Validate(&input{}, "update"))
	if !errs.Has("name") {
		t.Fatalf("expected base required error, got %#v", errs)
	}
}

func TestRequiredBeforeOmitEmptyStillRuns(t *testing.T) {
	type input struct {
		Name string `validate:"required,omitempty,min=3"`
	}

	errs := validationErrors(t, Validate(&input{}))
	if len(errs) != 1 || errs[0].Rule != "required" {
		t.Fatalf("expected one required error, got %#v", errs)
	}
}

func TestLargeIntegerBoundsAreExact(t *testing.T) {
	type input struct {
		Value int64 `validate:"max=9007199254740992"`
	}
	errs := validationErrors(t, Validate(&input{Value: 9007199254740993}))
	if !errs.Has("value") {
		t.Fatalf("expected large integer max error, got %#v", errs)
	}

	type boundary struct {
		Value int64 `validate:"max=9007199254740992"`
	}
	if err := Validate(&boundary{Value: 9007199254740992}); err != nil {
		t.Fatalf("expected exact boundary to pass, got %v", err)
	}

	type unsigned struct {
		Value uint64 `validate:"max=18446744073709551615"`
	}
	if err := Validate(&unsigned{Value: 18446744073709551615}); err != nil {
		t.Fatalf("expected uint64 max boundary to pass, got %v", err)
	}
}

func TestGormOptionsFallBackToJSONFieldName(t *testing.T) {
	type input struct {
		Name string `gorm:"size:255" json:"name" validate:"required"`
	}
	errs := validationErrors(t, Validate(&input{}))
	if !errs.Has("name") {
		t.Fatalf("expected json field name, got %#v", errs)
	}
}

func TestGormColumnStillPreferred(t *testing.T) {
	type input struct {
		Name string `gorm:"column:display_name;size:255" json:"name" validate:"required"`
	}
	errs := validationErrors(t, Validate(&input{}))
	if !errs.Has("display_name") {
		t.Fatalf("expected gorm column field name, got %#v", errs)
	}
}

func TestNestedPointerStructValidation(t *testing.T) {
	type profile struct {
		DisplayName string `validate:"required"`
	}
	type input struct {
		Profile *profile
	}

	errs := validationErrors(t, Validate(&input{Profile: &profile{}}))
	if !errs.Has("profile.display_name") {
		t.Fatalf("expected nested pointer field error, got %#v", errs)
	}
}

func TestInterfaceHeldPointerStructValidation(t *testing.T) {
	type profile struct {
		DisplayName string `validate:"required"`
	}
	type input struct {
		Profile any
	}

	errs := validationErrors(t, Validate(&input{Profile: &profile{}}))
	if !errs.Has("profile.display_name") {
		t.Fatalf("expected interface-held nested field error, got %#v", errs)
	}
}

func TestOmitEmptySkipsZeroNestedStruct(t *testing.T) {
	type address struct {
		Postcode string `validate:"required"`
		City     string
	}
	type input struct {
		Address address `validate:"omitempty"`
	}

	if err := Validate(&input{}); err != nil {
		t.Fatalf("expected zero optional address to be omitted, got %v", err)
	}
}

func TestOmitEmptyStillValidatesPartialNestedStruct(t *testing.T) {
	type address struct {
		Postcode string `validate:"required"`
		City     string
	}
	type input struct {
		Address address `validate:"omitempty"`
	}

	errs := validationErrors(t, Validate(&input{Address: address{City: "London"}}))
	if !errs.Has("address.postcode") {
		t.Fatalf("expected partial address child error, got %#v", errs)
	}
}

func TestGroupOmitEmptyDoesNotSuppressBaseNestedRules(t *testing.T) {
	type address struct {
		Postcode string `validate:"required"`
	}
	type input struct {
		Address address `validate_update:"omitempty"`
	}

	errs := validationErrors(t, Validate(&input{}, "update"))
	if !errs.Has("address.postcode") {
		t.Fatalf("expected base nested rule to remain active, got %#v", errs)
	}
}

func TestBaseOmitEmptyDoesNotSuppressGroupNestedRules(t *testing.T) {
	type address struct {
		Postcode string `validate_create:"required"`
	}
	type input struct {
		Address address `validate:"omitempty"`
	}

	if err := Validate(&input{}); err != nil {
		t.Fatalf("expected base validation to omit address, got %v", err)
	}
	errs := validationErrors(t, Validate(&input{}, "create"))
	if !errs.Has("address.postcode") {
		t.Fatalf("expected create-group nested rule to remain active, got %#v", errs)
	}
}

type unexportedAddress struct {
	Postcode string `validate:"required"`
	City     string
}

func TestOmitEmptyUnexportedEmbeddedStruct(t *testing.T) {
	type input struct {
		unexportedAddress `validate:"omitempty"`
	}

	if err := Validate(&input{}); err != nil {
		t.Fatalf("expected zero unexported embedding to be omitted, got %v", err)
	}

	model := &input{}
	model.City = "London"
	errs := validationErrors(t, Validate(model))
	if !errs.Has("unexported_address.postcode") {
		t.Fatalf("expected populated embedding child error, got %#v", errs)
	}
}

func TestZeroTimeInLocationIsEmpty(t *testing.T) {
	zeroInLocation := time.Time{}.In(time.FixedZone("UTC+1", 3600))

	type requiredInput struct {
		PublishedAt time.Time `validate:"required"`
	}
	errs := validationErrors(t, Validate(&requiredInput{PublishedAt: zeroInLocation}))
	if len(errs) != 1 || errs[0].Rule != "required" {
		t.Fatalf("expected one required error, got %#v", errs)
	}

	type optionalInput struct {
		PublishedAt time.Time `validate:"omitempty,min=1"`
	}
	if err := Validate(&optionalInput{PublishedAt: zeroInLocation}); err != nil {
		t.Fatalf("expected zero timestamp to be omitted, got %v", err)
	}
}
