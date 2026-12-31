// Package validation provides struct-tag based model validation.
package validation

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	neaterrors "github.com/dracory/neat/errors"
	"github.com/dracory/neat/support/structref"
)

// RuleFunc reports whether value satisfies a validation rule. Param contains
// the value after "=" in rules such as min=3.
type RuleFunc func(value any, param string) bool

// SelfValidator can be implemented by a model to add custom validation after
// its tag rules have passed.
type SelfValidator interface {
	Validate() error
}

// Validator validates structs using validate struct tags.
type Validator struct {
	mu           sync.RWMutex
	rules        map[string]RuleFunc
	translations map[string]map[string]string
	locale       string
}

var defaultMessages = map[string]string{
	"required":     "{field} is required",
	"email":        "{field} must be a valid email address",
	"url":          "{field} must be a valid URL",
	"min":          "{field} must be at least {param}",
	"max":          "{field} must be at most {param}",
	"len":          "{field} must have length {param}",
	"numeric":      "{field} must be numeric",
	"alpha":        "{field} must contain only letters",
	"alphanumeric": "{field} must contain only letters and numbers",
	"custom":       "{field} is invalid",
}

var globalValidator = newValidator()

// New returns a validator initialized with the currently registered global
// rules, translations, and locale.
func New() *Validator {
	return globalValidator.clone()
}

// Validate validates data with the global validator. Data must be a struct or
// a pointer to a struct.
func Validate(data any, groups ...string) error {
	return globalValidator.Validate(data, groups...)
}

// RegisterRule registers a custom rule on the global validator.
func RegisterRule(name string, rule RuleFunc) error {
	return globalValidator.RegisterRule(name, rule)
}

// RegisterTranslations registers message templates for a locale on the global
// validator. Templates may use {field} and {param} placeholders.
func RegisterTranslations(locale string, messages map[string]string) {
	globalValidator.RegisterTranslations(locale, messages)
}

// SetLocale sets the locale used by the global validator.
func SetLocale(locale string) {
	globalValidator.SetLocale(locale)
}

func newValidator() *Validator {
	return &Validator{
		rules: map[string]RuleFunc{
			"required":     requiredRule,
			"email":        emailRule,
			"url":          urlRule,
			"min":          minRule,
			"max":          maxRule,
			"len":          lenRule,
			"numeric":      numericRule,
			"alpha":        alphaRule,
			"alphanumeric": alphanumericRule,
		},
		translations: map[string]map[string]string{
			"en": copyMessages(defaultMessages),
		},
		locale: "en",
	}
}

func (v *Validator) clone() *Validator {
	v.mu.RLock()
	defer v.mu.RUnlock()

	clone := &Validator{
		rules:        make(map[string]RuleFunc, len(v.rules)),
		translations: make(map[string]map[string]string, len(v.translations)),
		locale:       v.locale,
	}
	for name, rule := range v.rules {
		clone.rules[name] = rule
	}
	for locale, messages := range v.translations {
		clone.translations[locale] = copyMessages(messages)
	}
	return clone
}

func copyMessages(messages map[string]string) map[string]string {
	copied := make(map[string]string, len(messages))
	for key, value := range messages {
		copied[key] = value
	}
	return copied
}

// RegisterRule registers a custom validation rule. Rule names must contain
// only letters, numbers, underscores, and hyphens.
func (v *Validator) RegisterRule(name string, rule RuleFunc) error {
	name = strings.TrimSpace(name)
	if name == "" || rule == nil {
		return errors.New("validation rule name and function are required")
	}
	for _, r := range name {
		if !isASCIILetter(r) && (r < '0' || r > '9') && r != '_' && r != '-' {
			return fmt.Errorf("invalid validation rule name %q", name)
		}
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if _, exists := v.rules[name]; exists {
		return neaterrors.ValidationDuplicateRule.Args(name)
	}
	v.rules[name] = rule
	return nil
}

// RegisterTranslations registers or overrides message templates for a locale.
func (v *Validator) RegisterTranslations(locale string, messages map[string]string) {
	locale = strings.TrimSpace(locale)
	if locale == "" || len(messages) == 0 {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.translations[locale] == nil {
		v.translations[locale] = make(map[string]string, len(messages))
	}
	for rule, message := range messages {
		v.translations[locale][rule] = message
	}
}

// SetLocale sets the locale used for validation messages.
func (v *Validator) SetLocale(locale string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.locale = strings.TrimSpace(locale)
}

// Validate validates data using rules declared in validate tags. Rules in the
// base validate tag always run; rules in validate_<group> tags run when that
// group is requested. If the model implements Validate() error, that custom
// validation runs after successful tag validation.
func (v *Validator) Validate(data any, groups ...string) error {
	if data == nil {
		return neaterrors.ValidationEmptyData
	}

	value := reflect.ValueOf(data)
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return neaterrors.ValidationEmptyData
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return neaterrors.ValidationDataInvalidType
	}

	rules, translations, locale := v.snapshot()
	groupSet := make(map[string]bool, len(groups))
	for _, group := range groups {
		group = strings.TrimSpace(group)
		if group != "" {
			groupSet[group] = true
		}
	}

	fieldErrors := validateStruct(value, "", groupSet, rules, translations, locale, make(map[visitKey]bool))
	if len(fieldErrors) == 0 {
		if selfValidator, ok := data.(SelfValidator); ok {
			if err := selfValidator.Validate(); err != nil {
				fieldErrors = append(fieldErrors, FieldError{
					Rule:    "custom",
					Message: err.Error(),
					Err:     err,
				})
			}
		}
	}
	if len(fieldErrors) > 0 {
		return Errors(fieldErrors)
	}
	return nil
}

func (v *Validator) snapshot() (map[string]RuleFunc, map[string]map[string]string, string) {
	v.mu.RLock()
	defer v.mu.RUnlock()

	rules := make(map[string]RuleFunc, len(v.rules))
	for name, rule := range v.rules {
		rules[name] = rule
	}
	translations := make(map[string]map[string]string, len(v.translations))
	for locale, messages := range v.translations {
		translations[locale] = copyMessages(messages)
	}
	return rules, translations, v.locale
}

func validateStruct(value reflect.Value, prefix string, groups map[string]bool, rules map[string]RuleFunc, translations map[string]map[string]string, locale string, seen map[visitKey]bool) []FieldError {
	keys := valueIdentities(value)
	for _, key := range keys {
		if seen[key] {
			return nil
		}
	}
	for _, key := range keys {
		seen[key] = true
		defer delete(seen, key)
	}

	value = dereference(value)
	if !value.IsValid() || value.Kind() != reflect.Struct {
		return nil
	}
	if value.CanAddr() {
		key := visitKey{typeOfValue: value.Type(), pointer: value.Addr().Pointer()}
		if seen[key] {
			return nil
		}
		seen[key] = true
		defer delete(seen, key)
	}

	result := make([]FieldError, 0)
	typeOfValue := value.Type()
	for i := 0; i < value.NumField(); i++ {
		structField := typeOfValue.Field(i)
		if structField.PkgPath != "" && !structField.Anonymous {
			continue
		}

		fieldValue := value.Field(i)
		fieldName := fieldLabel(structField)
		if prefix != "" {
			fieldName = prefix + "." + fieldName
		}

		result = append(result, validateRuleTag(structField.Tag.Get("validate"), fieldName, fieldValue, rules, translations, locale)...)

		groupNames := make([]string, 0, len(groups))
		for group := range groups {
			groupNames = append(groupNames, group)
		}
		sort.Strings(groupNames)
		for _, group := range groupNames {
			result = append(result, validateRuleTag(structField.Tag.Get("validate_"+group), fieldName, fieldValue, rules, translations, locale)...)
		}

		if isNestedStruct(fieldValue) {
			result = append(result, validateStruct(fieldValue, fieldName, groups, rules, translations, locale, seen)...)
		}
	}
	return result
}

func validateRuleTag(tag string, fieldName string, fieldValue reflect.Value, rules map[string]RuleFunc, translations map[string]map[string]string, locale string) []FieldError {
	result := make([]FieldError, 0)
	for _, definition := range parseTagRules(tag) {
		if definition.name == "omitempty" {
			if !requiredRule(fieldValueInterface(fieldValue), "") {
				return result
			}
			continue
		}
		rule, exists := rules[definition.name]
		if !exists {
			result = append(result, FieldError{
				Field:   fieldName,
				Rule:    definition.name,
				Param:   definition.param,
				Message: fmt.Sprintf("unknown validation rule %q for %s", definition.name, humanizeField(fieldName)),
			})
			continue
		}
		if !rule(fieldValueInterface(fieldValue), definition.param) {
			result = append(result, FieldError{
				Field:   fieldName,
				Rule:    definition.name,
				Param:   definition.param,
				Message: messageFor(fieldName, definition, translations, locale),
			})
		}
	}
	return result
}

type visitKey struct {
	typeOfValue reflect.Type
	pointer     uintptr
}

func valueIdentities(value reflect.Value) []visitKey {
	if !value.IsValid() {
		return nil
	}

	keys := make([]visitKey, 0, 2)
	current := value
	for current.IsValid() && current.Kind() == reflect.Interface {
		if current.IsNil() {
			return keys
		}
		current = current.Elem()
	}
	if current.IsValid() && current.Kind() == reflect.Pointer {
		if current.IsNil() {
			return keys
		}
		keys = append(keys, visitKey{typeOfValue: current.Type().Elem(), pointer: current.Pointer()})
	}

	return keys
}

type parsedRule struct {
	name  string
	param string
}

func parseTagRules(tag string) []parsedRule {
	if strings.TrimSpace(tag) == "" || tag == "-" {
		return nil
	}
	parts := strings.Split(tag, ",")
	rules := make([]parsedRule, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, param, _ := strings.Cut(part, "=")
		rules = append(rules, parsedRule{name: strings.TrimSpace(name), param: strings.TrimSpace(param)})
	}
	return rules
}

func fieldValueInterface(value reflect.Value) any {
	if !value.IsValid() {
		return nil
	}
	if value.CanInterface() {
		return value.Interface()
	}
	return nil
}

func isNestedStruct(value reflect.Value) bool {
	value = dereference(value)
	if !value.IsValid() || value.Kind() != reflect.Struct {
		return false
	}
	return value.Type() != reflect.TypeOf(time.Time{})
}

func fieldLabel(field reflect.StructField) string {
	return structref.FieldColumnName(field)
}

func humanizeField(field string) string {
	field = strings.ReplaceAll(field, ".", " ")
	field = strings.ReplaceAll(field, "_", " ")
	return field
}

func messageFor(field string, rule parsedRule, translations map[string]map[string]string, locale string) string {
	template := translations[locale][rule.name]
	if template == "" && locale != "en" {
		template = translations["en"][rule.name]
	}
	if template == "" {
		template = defaultMessages[rule.name]
	}
	if template == "" {
		template = defaultMessages["custom"]
	}
	template = strings.ReplaceAll(template, "{field}", humanizeField(field))
	template = strings.ReplaceAll(template, "{param}", rule.param)
	return template
}
