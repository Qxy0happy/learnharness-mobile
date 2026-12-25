package agent

import (
	"slices"
	"testing"
)

func TestStripModelValueDebris(t *testing.T) {
	cases := map[string]string{
		`":parmenides"`: "parmenides",
		" `predict` ":   "predict",
		": value ":      "value",
		`..."a"`:        "a",
		`text.`:         "text",
	}
	for in, want := range cases {
		if got := StripModelValueDebris(in); got != want {
			t.Errorf("StripModelValueDebris(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHealEncodedArguments(t *testing.T) {
	schema := Object([]Prop{
		PropOf("type", Literals([]string{"predict", "check"}, "")),
		PropOf("rung", &Schema{AnyOf: []*Schema{Literal("R0", ""), Null()}}),
		PropOf("retest", Bool("")),
		PropOf("count", &Schema{Type: "integer"}),
		PropOf("target", Array(String(""), 0, "")),
	}, nil, "")

	in := map[string]any{
		"type":   `"predict"`,
		"rung":   `null`,
		"retest": `true`,
		"count":  `3`,
		"target": `["a","b"]`,
	}
	got := HealEncodedArguments(in, schema)
	if got["type"] != "predict" || got["rung"] != nil || got["retest"] != true || got["count"] != float64(3) {
		t.Fatalf("healed = %#v", got)
	}
	if arr, ok := got["target"].([]any); !ok || len(arr) != 2 {
		t.Fatalf("target = %#v", got["target"])
	}
	if again := HealEncodedArguments(got, schema); len(ValidateSchema(schema, again)) != 0 {
		t.Fatalf("second heal invalid: %v", ValidateSchema(schema, again))
	}
	bad := HealEncodedArguments(map[string]any{"type": "nonsense"}, schema)
	if bad["type"] != "nonsense" {
		t.Fatalf("bad changed: %#v", bad)
	}
	if probs := ValidateSchema(schema, bad); len(probs) == 0 {
		t.Fatal("expected structural rejection")
	}
}

func TestNormalizeArgumentsConvertsAndCleans(t *testing.T) {
	schema := Object([]Prop{
		PropOf("question", String("")),
		PropOf("value", &Schema{Type: "integer", Minimum: 1}),
	}, []string{"question"}, "")
	got, probs := NormalizeArguments(schema, map[string]any{"question": 17, "value": "3", "unknown": true})
	if len(probs) != 0 {
		t.Fatalf("problems = %v", probs)
	}
	if got["question"] != "17" || got["value"] != float64(3) {
		t.Fatalf("normalized = %#v", got)
	}
	if _, ok := got["unknown"]; ok {
		t.Fatalf("unknown key not cleaned: %#v", got)
	}
	_, probs = NormalizeArguments(schema, map[string]any{})
	if !slices.Contains(probs, `missing required property "question"`) {
		t.Fatalf("missing required problem = %v", probs)
	}
}
