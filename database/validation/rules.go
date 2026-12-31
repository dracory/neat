package validation

import (
	"math"
	"math/big"
	"net/mail"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"time"
	"unicode"
)

var (
	alphaPattern        = regexp.MustCompile(`^[A-Za-z]+$`)
	alphanumericPattern = regexp.MustCompile(`^[A-Za-z0-9]+$`)
)

func requiredRule(value any, _ string) bool {
	if value == nil {
		return false
	}
	return !isEmptyValue(reflect.ValueOf(value))
}

func isEmptyValue(value reflect.Value) bool {
	v := dereference(value)
	if !v.IsValid() {
		return true
	}
	if v.Type() == reflect.TypeOf(time.Time{}) && v.CanInterface() {
		return v.Interface().(time.Time).IsZero()
	}
	switch v.Kind() {
	case reflect.String, reflect.Array, reflect.Slice, reflect.Map, reflect.Chan:
		return v.Len() == 0
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Complex64, reflect.Complex128:
		return v.Complex() == 0
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	}
	return v.IsZero()
}

func emailRule(value any, _ string) bool {
	s, ok := stringValue(value)
	if !ok || s == "" {
		return false
	}
	address, err := mail.ParseAddress(s)
	return err == nil && address.Address == s
}

func urlRule(value any, _ string) bool {
	s, ok := stringValue(value)
	if !ok || s == "" {
		return false
	}
	parsed, err := url.ParseRequestURI(s)
	return err == nil && parsed.Scheme != "" && parsed.Host != ""
}

func numericRule(value any, _ string) bool {
	_, ok := numericValue(value)
	return ok
}

func alphaRule(value any, _ string) bool {
	s, ok := stringValue(value)
	return ok && alphaPattern.MatchString(s)
}

func alphanumericRule(value any, _ string) bool {
	s, ok := stringValue(value)
	return ok && alphanumericPattern.MatchString(s)
}

func stringValue(value any) (string, bool) {
	v := dereference(reflect.ValueOf(value))
	if !v.IsValid() || v.Kind() != reflect.String {
		return "", false
	}
	return v.String(), true
}

func minRule(value any, param string) bool {
	comparison, ok := compareMeasuredValue(value, param)
	return ok && comparison >= 0
}

func maxRule(value any, param string) bool {
	comparison, ok := compareMeasuredValue(value, param)
	return ok && comparison <= 0
}

func lenRule(value any, param string) bool {
	comparison, ok := compareMeasuredValue(value, param)
	return ok && comparison == 0
}

// compareMeasuredValue compares a numeric value or a length with a tag
// parameter. Integer-sized values use exact rational comparisons so large
// int64 and uint64 values do not pass incorrect bounds through float64
// rounding. Floating-point values retain ordinary float64 comparison
// semantics.
func compareMeasuredValue(value any, param string) (int, bool) {
	v := dereference(reflect.ValueOf(value))
	if !v.IsValid() {
		return 0, false
	}

	switch v.Kind() {
	case reflect.String, reflect.Array, reflect.Slice, reflect.Map, reflect.Chan:
		return compareIntExactly(int64(v.Len()), param)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return compareIntExactly(v.Int(), param)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return compareUintExactly(v.Uint(), param)
	case reflect.Float32, reflect.Float64:
		return compareFloat(v.Float(), param)
	}
	return 0, false
}

func compareIntExactly(value int64, param string) (int, bool) {
	bound, ok := new(big.Rat).SetString(param)
	if !ok {
		return 0, false
	}
	return new(big.Rat).SetInt64(value).Cmp(bound), true
}

func compareUintExactly(value uint64, param string) (int, bool) {
	bound, ok := new(big.Rat).SetString(param)
	if !ok {
		return 0, false
	}
	integer := new(big.Int).SetUint64(value)
	return new(big.Rat).SetInt(integer).Cmp(bound), true
}

func compareFloat(value float64, param string) (int, bool) {
	bound, err := strconv.ParseFloat(param, 64)
	if err != nil || math.IsNaN(value) || math.IsNaN(bound) {
		return 0, false
	}
	if value < bound {
		return -1, true
	}
	if value > bound {
		return 1, true
	}
	return 0, true
}

func numericValue(value any) (float64, bool) {
	v := dereference(reflect.ValueOf(value))
	if !v.IsValid() {
		return 0, false
	}
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(v.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(v.Uint()), true
	case reflect.Float32, reflect.Float64:
		return v.Float(), true
	case reflect.String:
		number, err := strconv.ParseFloat(v.String(), 64)
		return number, err == nil
	}
	return 0, false
}

func dereference(value reflect.Value) reflect.Value {
	for value.IsValid() && (value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface) {
		if value.IsNil() {
			return reflect.Value{}
		}
		value = value.Elem()
	}
	return value
}

func isASCIILetter(r rune) bool {
	return unicode.IsLetter(r) && r <= unicode.MaxASCII
}
