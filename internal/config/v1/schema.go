package v1

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// schemaTag splits a json/yaml struct tag into its field name (first comma-
// separated component), handling the "-" / ",omitempty" conventions.
func schemaTag(tag string) string {
	if tag == "" || tag == "-" {
		return ""
	}
	if i := strings.IndexByte(tag, ','); i >= 0 {
		return tag[:i]
	}
	return tag
}

// schemaEnumValues reads the custom "schemaEnum" struct tag, a comma-
// separated list of allowed values, producing a JSON Schema "enum" entry.
func schemaEnumValues(f reflect.StructField) []any {
	raw, ok := f.Tag.Lookup("schemaEnum")
	if !ok || raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]any, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// jsonSchemaProperty builds a JSON Schema fragment for a Go struct field.
func jsonSchemaProperty(f reflect.StructField) map[string]any {
	prop := map[string]any{}

	// Determine whether the field is optional (omitempty in both json and yaml
	// tags). version is always required.
	jsonTag := schemaTag(f.Tag.Get("json"))
	if jsonTag == "omitempty" {
		// ",omitempty" only — field name comes from the Go field name.
		jsonTag = ""
	}

	switch f.Type.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		prop["type"] = "integer"
	case reflect.Bool:
		prop["type"] = "boolean"
	case reflect.String:
		prop["type"] = "string"
	case reflect.Slice, reflect.Array:
		prop["type"] = "array"
		switch f.Type.Elem().Kind() {
		case reflect.String:
			prop["items"] = map[string]any{"type": "string"}
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			prop["items"] = map[string]any{"type": "integer"}
		default:
			if f.Type.Elem().Kind() == reflect.Struct {
				prop["items"] = buildSchema(f.Type.Elem())
			} else {
				prop["items"] = map[string]any{}
			}
		}
	default:
		prop["type"] = "object"
	}

	if enum := schemaEnumValues(f); enum != nil {
		prop["enum"] = enum
	}
	if pattern, ok := f.Tag.Lookup("schemaPattern"); ok && pattern != "" {
		prop["pattern"] = pattern
	}
	return prop
}

// JSONSchema generates a JSON Schema (draft-07) document derived from the
// Config struct via reflection. This guarantees the schema and the Go model
// are the same source of truth.
func JSONSchema() map[string]any {
	return buildSchema(reflect.TypeOf(Config{}))
}

func buildSchema(t reflect.Type) map[string]any {
	schema := map[string]any{
		"$schema":              "http://json-schema.org/draft-07/schema#",
		"type":                 "object",
		"additionalProperties": false,
	}

	if t.Kind() != reflect.Struct {
		return schema
	}

	properties := map[string]any{}
	var required []string

	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}

		// Prefer the json tag for the property name; fall back to yaml.
		name := schemaTag(f.Tag.Get("json"))
		if name == "" || name == "omitempty" {
			name = schemaTag(f.Tag.Get("yaml"))
		}
		if name == "" || name == "omitempty" {
			name = strings.ToLower(f.Name)
		}

		// A field is required unless both its json and yaml tags carry
		// omitempty (or it is explicitly optional).
		jsonOmitempty := strings.Contains(f.Tag.Get("json"), "omitempty")
		yamlOmitempty := strings.Contains(f.Tag.Get("yaml"), "omitempty")
		if !jsonOmitempty && !yamlOmitempty {
			required = append(required, name)
		}

		if f.Type.Kind() == reflect.Struct && f.Type.Name() != "" {
			// Nested struct: recurse to build its properties.
			nested := buildSchema(f.Type)
			properties[name] = nested
		} else if f.Type.Kind() == reflect.Map && f.Type.Elem().Kind() == reflect.Struct {
			// Map of structs (e.g. run.profiles): each value is validated
			// against the value type's schema.
			properties[name] = map[string]any{
				"type":                 "object",
				"additionalProperties": buildSchema(f.Type.Elem()),
			}
		} else {
			properties[name] = jsonSchemaProperty(f)
		}
	}

	schema["properties"] = properties
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

// MarshalJSONSchema returns the generated JSON Schema as canonical JSON bytes.
func MarshalJSONSchema() ([]byte, error) {
	doc := JSONSchema()
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal json schema: %w", err)
	}
	return out, nil
}
