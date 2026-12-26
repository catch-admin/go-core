package excel

import (
	"encoding"
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"

	"go.laravel.com/numeric"
)

var (
	textMarshaler   = reflect.TypeFor[encoding.TextMarshaler]()
	textUnmarshaler = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// Excel keeps at most 15 significant digits in numeric cells.
const firstLongInteger = 1_000_000_000_000_000

func scalar(kind reflect.Kind) bool {
	switch kind {
	case reflect.String, reflect.Bool, reflect.Float32, reflect.Float64,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

func (c column) encode(row reflect.Value) (any, error) {
	v := row.Field(c.field)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, nil
		}
		v = v.Elem()
	}
	if c.text {
		b, err := v.Addr().Interface().(encoding.TextMarshaler).MarshalText()
		return string(b), err
	}
	switch v.Kind() {
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n := v.Int()
		if n >= firstLongInteger || n <= -firstLongInteger {
			return strconv.FormatInt(n, 10), nil
		}
		return n, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n := v.Uint()
		if n >= firstLongInteger {
			return strconv.FormatUint(n, 10), nil
		}
		return n, nil
	case reflect.Float32:
		return float32(v.Float()), nil
	case reflect.Float64:
		return v.Float(), nil
	}
	return v.String(), nil
}

// decode returns a message for the correction workbook, or an empty string on success.
func (c column) decode(row reflect.Value, raw string) string {
	if !c.isString && !c.text {
		raw = strings.TrimSpace(raw)
	}
	if raw == "" {
		return ""
	}
	v := row.Field(c.field)
	if v.Kind() == reflect.Pointer {
		v.Set(reflect.New(v.Type().Elem()))
		v = v.Elem()
	}
	if c.text {
		if err := v.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(raw)); err != nil {
			return c.title + "：" + err.Error()
		}
		return ""
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return c.title + "请填写 TRUE、FALSE、1 或 0"
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(integerText(raw), 10, v.Type().Bits())
		if err != nil {
			return c.numberError(err, "应为整数")
		}
		v.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(integerText(raw), 10, v.Type().Bits())
		if err != nil {
			return c.numberError(err, "应为非负整数")
		}
		v.SetUint(n)
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(raw, v.Type().Bits())
		if err != nil {
			return c.numberError(err, "应为数字")
		}
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return c.title + "：请填写有限数值"
		}
		v.SetFloat(n)
	}
	return ""
}

// Normalize only exact integers. ParseInt and ParseUint still enforce the field width.
func integerText(raw string) string {
	if !strings.ContainsAny(raw, ".eE") {
		return raw
	}
	n, err := numeric.Parse(raw)
	if err != nil {
		return raw
	}
	whole := n.Round(0)
	if !n.Equal(whole) {
		return raw
	}
	return whole.String()
}

func (c column) numberError(err error, message string) string {
	if errors.Is(err, strconv.ErrRange) {
		return c.title + "超出允许的数值范围"
	}
	return c.title + message
}
