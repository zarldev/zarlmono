package guardrails

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/internal/argnum"
)

const (
	schemaTypeStr   = "string"
	schemaObj       = "object"
	jsonTypeInteger = "integer"
	jsonTypeNumber  = "number"

	// Used by verdictResponseFormat's hand-built llm.ResponseFormat.Schema
	// (a structured-output schema map, distinct from tool ToolSpec.Parameters).
	schemaKeyType     = "type"
	schemaProps       = "properties"
	schemaKeyEnum     = "enum"
	schemaKeyRequired = "required"
)

// validateJSONSchema checks value against the subset of JSON Schema our tools
// actually declare. Supports:
//
//   - Type: string | integer | number | boolean | array | object | null
//   - Required: [field, ...]
//   - Properties: { field: schema }   (recursive)
//   - Items: schema                   (per-element type check)
//   - Enum: [allowed, ...]
//   - AdditionalProperties: false     (rejects unknown keys)
//
// Returns nil when value satisfies schema. Error messages name the dotted
// field path so the LLM can fix the specific argument.
//
// Structured tool calls supply json.Number. Preserve its exact value when
// checking integer constraints and numeric enums.
func validateJSONSchema(schema llm.Schema, value any) error {
	return validateAt(schema, value, "")
}

func validateAt(schema llm.Schema, value any, path string) error {
	if schema.Type != "" {
		if err := checkType(schema.Type, value, path); err != nil {
			return err
		}
	}
	// Enum is one Go type now (the typed Schema canonicalises it), so there's
	// no []string-vs-[]any reconciliation here any more.
	if len(schema.Enum) > 0 {
		if !slices.ContainsFunc(schema.Enum, func(e any) bool { return enumMatches(e, value) }) {
			return fmt.Errorf("%s: value %v not in enum %v", fieldPath(path), value, schema.Enum)
		}
	}
	if obj, ok := value.(map[string]any); ok {
		if err := validateObject(schema, obj, path); err != nil {
			return err
		}
	}
	if arr, ok := value.([]any); ok && schema.Items != nil {
		for i, v := range arr {
			if err := validateAt(*schema.Items, v, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateObject(schema llm.Schema, obj map[string]any, path string) error {
	for _, k := range schema.Required {
		if _, present := obj[k]; !present {
			return fmt.Errorf("missing required field %q; expected arguments %s", joinPath(path, k), schemaArguments(schema))
		}
	}
	for name, sub := range schema.Properties {
		v, present := obj[name]
		if !present {
			continue
		}
		if err := validateAt(sub, v, joinPath(path, name)); err != nil {
			return err
		}
	}
	if allow, ok := schema.AdditionalProperties.(bool); ok && !allow && schema.Properties != nil {
		for name := range obj {
			if _, declared := schema.Properties[name]; !declared {
				return fmt.Errorf("unexpected field %q; expected arguments %s", joinPath(path, name), schemaArguments(schema))
			}
		}
	}
	return nil
}

func enumMatches(allowed, value any) bool {
	_, allowedNumber := allowed.(json.Number)
	_, valueNumber := value.(json.Number)
	if !allowedNumber && !valueNumber {
		if allowed == nil || value == nil {
			return allowed == nil && value == nil
		}
		// An interface field can hold a slice even in a comparable struct.
		return reflect.ValueOf(allowed).Comparable() && reflect.ValueOf(value).Comparable() && allowed == value
	}
	want, ok := enumDecimal(allowed)
	if !ok {
		return false
	}
	got, ok := enumDecimal(value)
	return ok && got.Equal(want)
}

func enumDecimal(value any) (argnum.Decimal, bool) {
	switch n := value.(type) {
	case json.Number:
		return argnum.Parse(string(n))
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, uintptr, float32, float64:
		// Use the JSON spelling of legacy numeric scalars; never coerce strings.
		raw, err := json.Marshal(n)
		if err == nil {
			return argnum.Parse(string(raw))
		}
	}
	return argnum.Decimal{}, false
}

func schemaArguments(schema llm.Schema) string {
	if len(schema.Properties) == 0 {
		return "{}"
	}
	required := make(map[string]struct{}, len(schema.Required))
	for _, name := range schema.Required {
		required[name] = struct{}{}
	}
	names := make([]string, 0, len(schema.Properties))
	for name := range schema.Properties {
		names = append(names, name)
	}
	slices.Sort(names)
	fields := make([]string, 0, len(names))
	for _, name := range names {
		field := name
		if _, ok := required[name]; !ok {
			field += "?"
		}
		field += ": " + schemaTypeName(schema.Properties[name])
		fields = append(fields, field)
	}
	return "{" + strings.Join(fields, ", ") + "}"
}

func schemaTypeName(schema llm.Schema) string {
	if len(schema.Enum) > 0 {
		values := make([]string, len(schema.Enum))
		for i, value := range schema.Enum {
			values[i] = fmt.Sprintf("%q", value)
		}
		return strings.Join(values, "|")
	}
	if schema.Type == "" {
		return "value"
	}
	return schema.Type
}

func checkType(want string, value any, path string) error {
	// null is permitted unless explicitly disallowed — matches LLM
	// behavior of omitting optional fields with null-ish values.
	if value == nil {
		return nil
	}
	actual := jsonType(value)
	if !typeMatches(want, actual) {
		return fmt.Errorf("%s: expected %s, got %s", fieldPath(path), want, actual)
	}
	return nil
}

// jsonType treats whole numbers as integers regardless of JSON spelling.
func jsonType(value any) string {
	switch v := value.(type) {
	case string:
		return schemaTypeStr
	case bool:
		return "boolean"
	case json.Number:
		d, ok := argnum.Parse(string(v))
		if !ok {
			return "invalid number"
		}
		if d.IsInteger() {
			return jsonTypeInteger
		}
		return jsonTypeNumber
	case float64:
		if v == float64(int64(v)) {
			return jsonTypeInteger
		}
		return jsonTypeNumber
	case float32:
		if float64(v) == float64(int64(v)) {
			return jsonTypeInteger
		}
		return jsonTypeNumber
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return jsonTypeInteger
	case map[string]any:
		return schemaObj
	case []any:
		return "array"
	case nil:
		return "null"
	default:
		return fmt.Sprintf("%T", value)
	}
}

func typeMatches(want, actual string) bool {
	if want == actual {
		return true
	}
	// integer satisfies number — JSON-schema convention.
	if want == jsonTypeNumber && actual == jsonTypeInteger {
		return true
	}
	return false
}

func fieldPath(p string) string {
	if p == "" {
		return "field"
	}
	return p
}

func joinPath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "." + name
}
