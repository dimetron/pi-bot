package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// object is a decoded JSON object that keeps its key order, as Python dicts do.
// A repeated key keeps its first position and its last value.
type object struct {
	keys []string
	vals map[string]any
}

func (o *object) set(k string, v any) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

// decodeJSON reads exactly one JSON value into *object, []any, string, json.Number, bool or nil.
func decodeJSON(r io.Reader) (any, error) {
	d := json.NewDecoder(r)
	d.UseNumber()
	v, err := decodeValue(d)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("extra data after JSON value")
	}
	return v, nil
}

func decodeValue(d *json.Decoder) (any, error) {
	tok, err := d.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch delim {
	case '{':
		o := &object{vals: map[string]any{}}
		for d.More() {
			kt, err := d.Token()
			if err != nil {
				return nil, err
			}
			v, err := decodeValue(d)
			if err != nil {
				return nil, err
			}
			o.set(kt.(string), v)
		}
		_, err := d.Token()
		return o, err
	case '[':
		a := []any{}
		for d.More() {
			v, err := decodeValue(d)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		_, err := d.Token()
		return a, err
	}
	return nil, fmt.Errorf("unexpected %v", delim)
}

// get is Python's dict.get(k): nil when v is not an object or has no such key.
func get(v any, k string) any {
	return getOr(v, k, nil)
}

// getOr is Python's dict.get(k, def): def only when the key is absent, not when it is null.
func getOr(v any, k string, def any) any {
	o, ok := v.(*object)
	if !ok || o == nil {
		return def
	}
	if x, ok := o.vals[k]; ok {
		return x
	}
	return def
}

func asObject(v any) *object {
	if o, ok := v.(*object); ok && o != nil {
		return o
	}
	return &object{vals: map[string]any{}}
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// truthy is Python's bool(v).
func truthy(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case json.Number:
		f, _ := v.Float64()
		return f != 0
	case []any:
		return len(v) > 0
	case *object:
		return v != nil && len(v.keys) > 0
	}
	return true
}

// number is Python's `v or 0` for a numeric field.
func number(v any) float64 {
	switch v := v.(type) {
	case json.Number:
		f, _ := v.Float64()
		return f
	case float64:
		return v
	}
	return 0
}

func isFloatLiteral(n json.Number) bool {
	return strings.ContainsAny(string(n), ".eE")
}

// pyNum renders a JSON number the way Python's str() and json.dumps do after json.load.
func pyNum(n json.Number) string {
	if !isFloatLiteral(n) {
		if i, ok := new(big.Int).SetString(string(n), 10); ok {
			return i.String()
		}
		return string(n)
	}
	f, err := n.Float64()
	if err != nil {
		return string(n)
	}
	return pyFloat(f)
}

// pyFloat is Python's float.__repr__: shortest round-trip digits, fixed for 1e-4 <= |f| < 1e16, else exponent.
func pyFloat(f float64) string {
	s := strconv.FormatFloat(f, 'e', -1, 64)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	mant, expStr, _ := strings.Cut(s, "e")
	exp, _ := strconv.Atoi(expStr)
	digits := strings.Replace(mant, ".", "", 1)
	var out string
	switch {
	case exp >= -4 && exp < 16 && exp >= 0:
		if len(digits) <= exp+1 {
			out = digits + strings.Repeat("0", exp+1-len(digits)) + ".0"
		} else {
			out = digits[:exp+1] + "." + digits[exp+1:]
		}
	case exp >= -4 && exp < 0:
		out = "0." + strings.Repeat("0", -exp-1) + digits
	default:
		out = digits[:1]
		if len(digits) > 1 {
			out += "." + digits[1:]
		}
		sign := "+"
		if exp < 0 {
			sign, exp = "-", -exp
		}
		out += fmt.Sprintf("e%s%02d", sign, exp)
	}
	if neg {
		out = "-" + out
	}
	return out
}

// pyFixed0 is Python's f"{x:.0f}" (round half to even).
func pyFixed0(f float64) string {
	return strconv.FormatFloat(f, 'f', 0, 64)
}

// pyStr is Python's str(v) for the scalar values the exporter interpolates.
func pyStr(v any) string {
	switch v := v.(type) {
	case nil:
		return "None"
	case bool:
		if v {
			return "True"
		}
		return "False"
	case string:
		return v
	case json.Number:
		return pyNum(v)
	}
	return pyJSON(v, false)
}

// title is Python's str.title().
func title(s string) string {
	var b strings.Builder
	prevCased := false
	for _, r := range s {
		if prevCased {
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(unicode.ToTitle(r))
		}
		prevCased = unicode.IsLetter(r)
	}
	return b.String()
}

// pyJSON is Python's json.dumps(v, indent=2, ensure_ascii=ascii).
func pyJSON(v any, ascii bool) string {
	var b strings.Builder
	writeJSON(&b, v, ascii, "")
	return b.String()
}

func writeJSON(b *strings.Builder, v any, ascii bool, indent string) {
	inner := indent + "  "
	switch v := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(v))
	case json.Number:
		b.WriteString(pyNum(v))
	case string:
		writeString(b, v, ascii)
	case []any:
		if len(v) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[")
		for i, x := range v {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString("\n" + inner)
			writeJSON(b, x, ascii, inner)
		}
		b.WriteString("\n" + indent + "]")
	case *object:
		if v == nil || len(v.keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{")
		for i, k := range v.keys {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString("\n" + inner)
			writeString(b, k, ascii)
			b.WriteString(": ")
			writeJSON(b, v.vals[k], ascii, inner)
		}
		b.WriteString("\n" + indent + "}")
	default:
		panic(fmt.Sprintf("pyJSON: unsupported %T", v))
	}
}

func writeString(b *strings.Builder, s string, ascii bool) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			switch {
			case r < 0x20 || (ascii && r > 0x7e):
				if r > 0xffff {
					hi, lo := utf16.EncodeRune(r)
					fmt.Fprintf(b, `\u%04x\u%04x`, hi, lo)
				} else {
					fmt.Fprintf(b, `\u%04x`, r)
				}
			default:
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}
