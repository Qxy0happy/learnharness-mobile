package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// Prop is one ordered property of an object schema.
type Prop struct {
	Name   string
	Schema *Schema
}

// Schema is a small JSON-Schema subset mirroring the desktop TypeBox schemas:
// objects with ordered properties, required fields, arrays, literals, unions,
// and scalar constraints. It marshals to desktop-shaped JSON Schema.
type Schema struct {
	Type        string
	Description string
	AnyOf       []*Schema
	HasConst    bool
	Const       any
	Properties  []Prop
	Required    []string
	Items       *Schema
	MinItems    int
	Minimum     int
	HasMinimum  bool
	MinLength   int
}

// Object constructs an object schema with the given required property names.
func Object(props []Prop, required []string, description string) *Schema {
	return &Schema{Type: "object", Properties: props, Required: required, Description: description}
}

// PropOf pairs a property name with its schema.
func PropOf(name string, schema *Schema) Prop { return Prop{Name: name, Schema: schema} }

// String constructs an unconstrained string schema.
func String(desc string) *Schema { return &Schema{Type: "string", Description: desc} }

// StringMin constructs a string schema with a minimum length.
func StringMin(minLen int, desc string) *Schema {
	return &Schema{Type: "string", MinLength: minLen, Description: desc}
}

// Bool constructs a boolean schema.
func Bool(desc string) *Schema { return &Schema{Type: "boolean", Description: desc} }

// Int constructs an integer schema with a minimum.
func Int(min int, desc string) *Schema {
	return &Schema{Type: "integer", Minimum: min, HasMinimum: true, Description: desc}
}

// Null constructs the null schema.
func Null() *Schema { return &Schema{Type: "null"} }

// Literal constructs a string literal schema.
func Literal(v string, desc string) *Schema {
	return &Schema{Type: "string", HasConst: true, Const: v, Description: desc}
}

// Literals constructs a union of string literal schemas.
func Literals(vals []string, desc string) *Schema {
	members := make([]*Schema, 0, len(vals))
	for _, v := range vals {
		members = append(members, &Schema{Type: "string", HasConst: true, Const: v})
	}
	return &Schema{AnyOf: members, Description: desc}
}

// Array constructs an array schema.
func Array(items *Schema, minItems int, desc string) *Schema {
	return &Schema{Type: "array", Items: items, MinItems: minItems, Description: desc}
}

// MarshalJSON renders the schema as a JSON Schema document.
func (s *Schema) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	first := true
	var marshalErr error
	add := func(key string, val any) {
		if marshalErr != nil {
			return
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		kb, err := json.Marshal(key)
		if err != nil {
			marshalErr = err
			return
		}
		b.Write(kb)
		b.WriteByte(':')
		vb, err := json.Marshal(val)
		if err != nil {
			marshalErr = err
			return
		}
		b.Write(vb)
	}
	if s.Type != "" {
		add("type", s.Type)
	}
	if s.Description != "" {
		add("description", s.Description)
	}
	if len(s.AnyOf) > 0 {
		add("anyOf", s.AnyOf)
	}
	if s.HasConst {
		add("const", s.Const)
	}
	if len(s.Properties) > 0 {
		var pb bytes.Buffer
		pb.WriteByte('{')
		for i, p := range s.Properties {
			if i > 0 {
				pb.WriteByte(',')
			}
			nb, _ := json.Marshal(p.Name)
			pb.Write(nb)
			pb.WriteByte(':')
			sb, err := json.Marshal(p.Schema)
			if err != nil {
				return nil, err
			}
			pb.Write(sb)
		}
		pb.WriteByte('}')
		b.WriteString(`,"properties":`)
		b.Write(pb.Bytes())
	}
	if len(s.Required) > 0 {
		add("required", s.Required)
	}
	if s.Items != nil {
		add("items", s.Items)
	}
	if s.MinItems > 0 {
		add("minItems", s.MinItems)
	}
	if s.HasMinimum {
		add("minimum", s.Minimum)
	}
	if s.MinLength > 0 {
		add("minLength", s.MinLength)
	}
	if marshalErr != nil {
		return nil, marshalErr
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// ParametersJSON returns the compact JSON encoding of the schema.
func (s *Schema) ParametersJSON() json.RawMessage {
	b, err := json.Marshal(s)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}

// StripModelValueDebris removes surrounding whitespace, colons, quotes, dots
// and backticks that models copy along with membership values (answer values,
// enum literals, target ids). It never touches free text.
func StripModelValueDebris(value string) string {
	isDebris := func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(":.\"'`", r)
	}
	return strings.TrimFunc(value, isDebris)
}

// NormalizeQuizType normalizes a persisted quiz/explain type value, tolerating
// model-copied debris. Unknown values degrade to "".
func NormalizeQuizType(raw any) string {
	s, ok := raw.(string)
	if !ok {
		return ""
	}
	switch StripModelValueDebris(s) {
	case "predict":
		return "predict"
	case "check":
		return "check"
	default:
		return ""
	}
}

func literalsOf(s *Schema) []any {
	if s == nil {
		return nil
	}
	if len(s.AnyOf) > 0 {
		var out []any
		for _, m := range s.AnyOf {
			out = append(out, literalsOf(m)...)
		}
		return out
	}
	if s.HasConst {
		return []any{s.Const}
	}
	return nil
}

func acceptsNull(s *Schema) bool {
	if s == nil {
		return false
	}
	if s.Type == "null" {
		return true
	}
	for _, m := range s.AnyOf {
		if m.Type == "null" {
			return true
		}
	}
	return false
}

func containsLiteral(lits []any, v any) bool {
	for _, l := range lits {
		if l == v {
			return true
		}
	}
	return false
}

// parseJSONAny decodes a JSON value without throwing; ok=false on malformed.
func parseJSONAny(raw string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	var extra any
	if err := dec.Decode(&extra); err == nil {
		return nil, false
	}
	return normalizeJSONNumber(v), true
}

func normalizeJSONNumber(v any) any {
	switch x := v.(type) {
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
		return x.String()
	case []any:
		for i := range x {
			x[i] = normalizeJSONNumber(x[i])
		}
	case map[string]any:
		for k := range x {
			x[k] = normalizeJSONNumber(x[k])
		}
	}
	return v
}

// HealEncodedArguments mirrors desktop healEncodedArguments: string values
// that are JSON-encoded stand-ins for literals, null, booleans, numbers or
// arrays are decoded when the property schema expects them. Well-formed
// arguments pass through untouched; unhealable strings remain for validation.
func HealEncodedArguments(args map[string]any, schema *Schema) map[string]any {
	if args == nil || schema == nil || schema.Type != "object" || len(schema.Properties) == 0 {
		return args
	}
	var healed map[string]any
	for _, prop := range schema.Properties {
		raw, ok := args[prop.Name]
		if !ok {
			continue
		}
		rawStr, ok := raw.(string)
		if !ok {
			continue
		}
		parsed, parsedOK := parseJSONAny(rawStr)
		var fixed any
		hasFixed := false
		lits := literalsOf(prop.Schema)
		if len(lits) > 0 {
			if containsLiteral(lits, rawStr) {
				continue
			}
			if parsedOK && containsLiteral(lits, parsed) {
				fixed, hasFixed = parsed, true
			}
		}
		if !hasFixed && parsedOK && parsed == nil && acceptsNull(prop.Schema) {
			fixed, hasFixed = nil, true
		}
		if !hasFixed && parsedOK && prop.Schema.Type == "boolean" {
			if b, ok := parsed.(bool); ok {
				fixed, hasFixed = b, true
			}
		}
		if !hasFixed && parsedOK && (prop.Schema.Type == "number" || prop.Schema.Type == "integer") {
			if f, ok := parsed.(float64); ok {
				fixed, hasFixed = f, true
			}
		}
		if !hasFixed && parsedOK && prop.Schema.Type == "array" {
			if arr, ok := parsed.([]any); ok {
				fixed, hasFixed = arr, true
			}
		}
		if hasFixed {
			if healed == nil {
				healed = make(map[string]any, len(args))
				for k, v := range args {
					healed[k] = v
				}
			}
			healed[prop.Name] = fixed
		}
	}
	if healed == nil {
		return args
	}
	return healed
}

// ConvertAndClean converts scalar wobbles the way TypeBox Value.Convert does
// at the desktop boundary and drops unknown object properties (Value.Clean).
func ConvertAndClean(schema *Schema, value any) any {
	if schema == nil {
		return value
	}
	if len(schema.AnyOf) > 0 {
		for _, member := range schema.AnyOf {
			cand := ConvertAndClean(member, value)
			if len(validateSchema(member, cand, "")) == 0 {
				return cand
			}
		}
		return value
	}
	if schema.HasConst {
		return value
	}
	switch schema.Type {
	case "string":
		switch v := value.(type) {
		case string:
			return v
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case int:
			return strconv.Itoa(v)
		case int64:
			return strconv.FormatInt(v, 10)
		case bool:
			return strconv.FormatBool(v)
		}
		return value
	case "number":
		switch v := value.(type) {
		case float64:
			return v
		case int:
			return float64(v)
		case int64:
			return float64(v)
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				return f
			}
		}
		return value
	case "integer":
		switch v := value.(type) {
		case float64:
			if v == math.Trunc(v) {
				return v
			}
		case int:
			return float64(v)
		case int64:
			return float64(v)
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f == math.Trunc(f) {
				return f
			}
		}
		return value
	case "boolean":
		switch v := value.(type) {
		case bool:
			return v
		case string:
			if v == "true" {
				return true
			}
			if v == "false" {
				return false
			}
		}
		return value
	case "array":
		arr, ok := value.([]any)
		if !ok {
			return value
		}
		out := make([]any, len(arr))
		for i, item := range arr {
			if schema.Items != nil {
				out[i] = ConvertAndClean(schema.Items, item)
			} else {
				out[i] = item
			}
		}
		return out
	case "object":
		m, ok := value.(map[string]any)
		if !ok {
			return value
		}
		out := make(map[string]any, len(m))
		for _, prop := range schema.Properties {
			raw, present := m[prop.Name]
			if !present {
				continue
			}
			out[prop.Name] = ConvertAndClean(prop.Schema, raw)
		}
		return out
	}
	return value
}

// ValidateSchema returns all structural problems for a value against schema.
func ValidateSchema(schema *Schema, value any) []string {
	return validateSchema(schema, value, "")
}

func validateSchema(schema *Schema, value any, path string) []string {
	if schema == nil {
		return nil
	}
	label := path
	if label == "" {
		label = "input"
	}
	if len(schema.AnyOf) > 0 {
		for _, member := range schema.AnyOf {
			if len(validateSchema(member, value, path)) == 0 {
				return nil
			}
		}
		return []string{fmt.Sprintf("%s must match one of the allowed forms", label)}
	}
	if schema.HasConst {
		if !jsonEqual(schema.Const, value) {
			return []string{fmt.Sprintf("%s must be %q", label, fmt.Sprint(schema.Const))}
		}
		if schema.Type == "" {
			return nil
		}
	}
	var problems []string
	if schema.Type != "" {
		switch schema.Type {
		case "object":
			m, ok := value.(map[string]any)
			if !ok {
				return append(problems, fmt.Sprintf("%s must be an object", label))
			}
			for _, req := range schema.Required {
				if _, ok := m[req]; !ok {
					problems = append(problems, fmt.Sprintf(`missing required property "%s"`, req))
				}
			}
			for _, prop := range schema.Properties {
				v, present := m[prop.Name]
				if !present {
					continue
				}
				childPath := prop.Name
				if path != "" {
					childPath = path + "." + prop.Name
				}
				problems = append(problems, validateSchema(prop.Schema, v, childPath)...)
			}
			return problems
		case "array":
			arr, ok := value.([]any)
			if !ok {
				return append(problems, fmt.Sprintf("%s must be an array", label))
			}
			if schema.MinItems > 0 && len(arr) < schema.MinItems {
				problems = append(problems, fmt.Sprintf("%s must have at least %d items", label, schema.MinItems))
			}
			if schema.Items != nil {
				for i, item := range arr {
					childPath := fmt.Sprintf("%s[%d]", label, i)
					problems = append(problems, validateSchema(schema.Items, item, childPath)...)
				}
			}
			return problems
		case "string":
			s, ok := value.(string)
			if !ok {
				return append(problems, fmt.Sprintf("%s must be a string", label))
			}
			if schema.MinLength > 0 && len([]rune(s)) < schema.MinLength {
				problems = append(problems, fmt.Sprintf("%s must not be shorter than %d characters", label, schema.MinLength))
			}
			return problems
		case "number", "integer":
			f, ok := asFloat(value)
			if !ok || (schema.Type == "integer" && f != math.Trunc(f)) {
				return append(problems, fmt.Sprintf("%s must be a number", label))
			}
			if schema.HasMinimum && f < float64(schema.Minimum) {
				problems = append(problems, fmt.Sprintf("%s must be at least %d", label, schema.Minimum))
			}
			return problems
		case "boolean":
			if _, ok := value.(bool); !ok {
				return append(problems, fmt.Sprintf("%s must be a boolean", label))
			}
			return problems
		case "null":
			if value != nil {
				problems = append(problems, fmt.Sprintf("%s must be null", label))
			}
			return problems
		}
	}
	return problems
}

func jsonEqual(a, b any) bool {
	if af, ok := asFloat(a); ok {
		if bf, ok := asFloat(b); ok {
			return af == bf
		}
	}
	return fmt.Sprint(a) == fmt.Sprint(b) && fmt.Sprintf("%T", a) == fmt.Sprintf("%T", b)
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

// NormalizeArguments applies healing, boundary conversion/cleaning, and
// structural validation. It returns the cleaned argument map and every
// structural problem.
func NormalizeArguments(schema *Schema, args map[string]any) (map[string]any, []string) {
	if args == nil {
		args = map[string]any{}
	}
	healed := HealEncodedArguments(args, schema)
	converted := ConvertAndClean(schema, healed)
	cleaned, ok := converted.(map[string]any)
	if !ok {
		cleaned = healed
	}
	problems := ValidateSchema(schema, converted)
	return cleaned, problems
}

// ArgumentInt extracts an integer argument from a cleaned map.
func ArgumentInt(m map[string]any, key string) (int, bool) {
	v, ok := m[key]
	if !ok {
		return 0, false
	}
	f, ok := asFloat(v)
	if !ok {
		return 0, false
	}
	return int(f), true
}

// ArgumentString extracts a string argument.
func ArgumentString(m map[string]any, key string) (string, bool) {
	v, ok := m[key]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

// ArgumentBool extracts a bool argument.
func ArgumentBool(m map[string]any, key string) (bool, bool) {
	v, ok := m[key]
	if !ok {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}
