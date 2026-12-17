package guardrails_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/guardrails"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

const (
	schemaKeyEnum     = "enum"
	schemaKeyRequired = "required"
)

type schemaTool struct{ schema llm.Schema }

func (s schemaTool) Definition() tools.ToolSpec {
	return tools.ToolSpec{Name: "schema-test", Parameters: s.schema}
}

func (schemaTool) Execute(context.Context, tools.ToolCall) (*tools.ToolResult, error) {
	return &tools.ToolResult{Success: true}, nil
}

func validateJSONSchema(t *testing.T, schema llm.Schema, value any) error {
	t.Helper()
	guard := guardrails.NewSchemaGuardrail(tools.NewRegistry(schemaTool{schema: schema}))
	arguments, ok := value.(map[string]any)
	if !ok {
		arguments = map[string]any{"value": value}
		schema = llm.SchemaFromMap(map[string]any{
			"type":       "object",
			"properties": map[string]any{"value": schema.Map()},
		})
		guard = guardrails.NewSchemaGuardrail(tools.NewRegistry(schemaTool{schema: schema}))
	}
	return guard.Before(t.Context(), tools.ToolCall{
		ToolName:  "schema-test",
		Arguments: tools.ToolParameters(arguments),
	})
}
func TestValidateJSONSchema_Types(t *testing.T) {
	schema := map[string]any{"type": "string"}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), "hello"); err != nil {
		t.Errorf("string value: %v", err)
	}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), 42); err == nil {
		t.Errorf("int value against string schema: want error")
	}
}

func TestValidateJSONSchema_IntegerFromFloat(t *testing.T) {
	schema := map[string]any{"type": "integer"}
	// JSON unmarshals "42" to float64(42); the validator should accept it.
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), float64(42)); err != nil {
		t.Errorf("float64(42) against integer schema: %v", err)
	}
	// A fractional float64 should fail.
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), 42.5); err == nil {
		t.Errorf("42.5 against integer schema: want error")
	}
}

func TestSchemaGuardrailGeneratedNumberFields(t *testing.T) {
	t.Parallel()
	type args struct {
		ID     int64         `json:"id"`
		Values []json.Number `json:"values"`
	}
	params := map[string]any{
		"id":     json.Number("9.007199254740993e15"),
		"values": []any{json.Number("0.1234567890123456789")},
	}
	if err := validateJSONSchema(t, tools.SchemaFor[args](), params); err != nil {
		t.Fatal(err)
	}
	got, err := tools.DecodeArgs[args](params)
	if err != nil || got.ID != 9007199254740993 || len(got.Values) != 1 || got.Values[0] != "0.1234567890123456789" {
		t.Fatalf("decoded %+v, err=%v", got, err)
	}
}

func TestSchemaGuardrailExactNumbers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, typ, raw string
		enum           []any
		valid          bool
	}{
		{"whole decimal", "integer", "42.0", []any{float64(42)}, true},
		{"exponent", "integer", "4.2e1", []any{42}, true},
		{"tiny fraction", "integer", "1e-999999999999999999999", nil, false},
		{"fraction", "number", "42.000000000000000001", nil, true},
		{"not rounded", "integer", "42.000000000000000001", nil, false},
		{"exact enum", "number", "9007199254740993.0", []any{int64(9007199254740993)}, true},
		{"adjacent enum", "number", "9007199254740993", []any{float64(9007199254740992)}, false},
		{"string enum", "number", "42", []any{"42"}, false},
		{"invalid syntax", "number", "01", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			schema := llm.Schema{Type: "array", Items: &llm.Schema{Type: tc.typ, Enum: tc.enum}}
			err := validateJSONSchema(t, schema, []any{json.Number(tc.raw)})
			if (err == nil) != tc.valid {
				t.Fatalf("%s: valid=%t, got %v", tc.raw, tc.valid, err)
			}
		})
	}
}

func TestValidateJSONSchema_IntegerSatisfiesNumber(t *testing.T) {
	schema := map[string]any{"type": "number"}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), float64(42)); err != nil {
		t.Errorf("integer against number schema: %v", err)
	}
}

func TestValidateJSONSchema_RequiredFields(t *testing.T) {
	schema := map[string]any{
		"type":            "object",
		schemaKeyRequired: []any{"command"},
		"properties": map[string]any{
			"command": map[string]any{"type": "string"},
		},
	}
	good := map[string]any{"command": "ls"}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), good); err != nil {
		t.Errorf("good value: %v", err)
	}
	bad := map[string]any{}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), bad); err == nil {
		t.Errorf("missing required: want error")
	}
}

func TestValidateJSONSchema_NestedProperty(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"opts": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"timeout": map[string]any{"type": "integer"},
				},
			},
		},
	}
	good := map[string]any{"opts": map[string]any{"timeout": float64(30)}}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), good); err != nil {
		t.Errorf("nested good: %v", err)
	}
	bad := map[string]any{"opts": map[string]any{"timeout": "not an int"}}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), bad); err == nil {
		t.Errorf("nested bad: want error")
	}
}

func TestValidateJSONSchema_Enum(t *testing.T) {
	schema := map[string]any{schemaKeyEnum: []any{"a", "b", "c"}}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), "a"); err != nil {
		t.Errorf("enum match: %v", err)
	}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), "d"); err == nil {
		t.Errorf("enum miss: want error")
	}
}

// tools.SchemaFor / service.Parameters build enum as []string (no JSON
// round-trip). The validator must enforce that shape too, else every
// in-process tool's enum constraint is silently un-checked.
func TestValidateJSONSchema_EnumStringSlice(t *testing.T) {
	schema := map[string]any{schemaKeyEnum: []string{"a", "b", "c"}}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), "a"); err != nil {
		t.Errorf("[]string enum match: %v", err)
	}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), "d"); err == nil {
		t.Errorf("[]string enum miss: want error")
	}
}

// required as []string (the SchemaFor / service.Parameters shape) must be
// honoured alongside the []any (MCP/dynamic) shape.
func TestValidateJSONSchema_RequiredStringSlice(t *testing.T) {
	schema := map[string]any{
		"type":            "object",
		schemaKeyRequired: []string{"command"},
		"properties": map[string]any{
			"command": map[string]any{"type": "string"},
		},
	}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), map[string]any{"command": "ls"}); err != nil {
		t.Errorf("[]string required good: %v", err)
	}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), map[string]any{}); err == nil {
		t.Errorf("[]string required missing: want error")
	}
}

func TestValidateJSONSchema_AdditionalPropertiesFalse(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"command": map[string]any{"type": "string"},
		},
		"additionalProperties": false,
	}
	good := map[string]any{"command": "ls"}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), good); err != nil {
		t.Errorf("declared field: %v", err)
	}
	bad := map[string]any{"command": "ls", "unknown": "x"}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), bad); err == nil {
		t.Errorf("undeclared field: want error")
	}
}

func TestValidateJSONSchema_NullPasses(t *testing.T) {
	// Optional fields commonly arrive nil from JSON. The validator
	// shouldn't trip on absent values — required does that job.
	schema := map[string]any{"type": "string"}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), nil); err != nil {
		t.Errorf("nil value: %v", err)
	}
}

func TestValidateJSONSchema_ArrayItems(t *testing.T) {
	schema := map[string]any{
		"type":  "array",
		"items": map[string]any{"type": "string"},
	}
	good := []any{"a", "b", "c"}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), good); err != nil {
		t.Errorf("string array: %v", err)
	}
	bad := []any{"a", 42, "c"}
	if err := validateJSONSchema(t, llm.SchemaFromMap(schema), bad); err == nil {
		t.Errorf("mixed array against string-items: want error")
	}
}
