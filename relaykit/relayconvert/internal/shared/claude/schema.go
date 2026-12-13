package claude

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

// topLevelUnionKeys are the schema combinators Claude rejects at the top level
// of input_schema ("input_schema does not support oneOf, allOf, or anyOf at the
// top level").
var topLevelUnionKeys = []string{"oneOf", "anyOf", "allOf"}

// FunctionParametersToInputSchema returns function parameters as a Claude
// input_schema, adding type and properties when they are missing or null.
// A top-level oneOf, anyOf or allOf is flattened into one object schema (see
// flattenTopLevelUnion) and its keywords are returned in flattened, so the
// caller can report the loss. ok is false when parameters are not a JSON
// object; the result is then an empty object schema.
func FunctionParametersToInputSchema(parameters any) (schema map[string]any, flattened []string, ok bool) {
	params, isNullOrEmpty, valid := normalizeSchemaObject(parameters)
	if !valid {
		return emptyInputSchema(), nil, false
	}
	if isNullOrEmpty {
		return emptyInputSchema(), nil, true
	}

	if flattenedSchema, keys, hasUnion := flattenTopLevelUnion(params); hasUnion {
		return flattenedSchema, keys, true
	}

	out := make(map[string]any, len(params)+2)
	maps.Copy(out, params)
	if out["type"] == nil {
		out["type"] = "object"
	}
	if out["properties"] == nil {
		out["properties"] = map[string]any{}
	}
	return out, nil, true
}

func emptyInputSchema() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}
}

func normalizeSchemaObject(parameters any) (params map[string]any, isNullOrEmpty bool, ok bool) {
	if parameters == nil {
		return nil, true, true
	}
	switch v := parameters.(type) {
	case map[string]any:
		if v == nil {
			return nil, true, true
		}
		return v, false, true
	case json.RawMessage:
		return unmarshalSchemaRaw(v)
	default:
		raw, err := kitutil.Marshal(v)
		if err != nil {
			return nil, false, false
		}
		return unmarshalSchemaRaw(raw)
	}
}

func unmarshalSchemaRaw(raw json.RawMessage) (map[string]any, bool, bool) {
	switch kitutil.GetJsonType(raw) {
	case "unknown", "null":
		return nil, true, true
	case "object":
		var parsed map[string]any
		if err := kitutil.Unmarshal(raw, &parsed); err != nil {
			return nil, false, false
		}
		if parsed == nil {
			return nil, true, true
		}
		return parsed, false, true
	default:
		return nil, false, false
	}
}

// flattenTopLevelUnion rewrites a schema whose top level is a oneOf, anyOf or
// allOf into a single object schema Claude accepts:
//
//   - properties of the top level and of every branch are merged; a name whose
//     schemas differ becomes a nested anyOf of the distinct schemas;
//   - required is the top level's required plus, per keyword, the
//     intersection of the branches' required for oneOf/anyOf and the union
//     for allOf;
//   - the union keywords are removed and type is set to "object"; every other
//     top-level keyword (description, additionalProperties, ...) is kept.
//
// Returns nil, nil, false when no union keyword is present at the top level.
func flattenTopLevelUnion(params map[string]any) (map[string]any, []string, bool) {
	var flattened []string
	for _, key := range topLevelUnionKeys {
		if _, exists := params[key]; exists {
			flattened = append(flattened, key)
		}
	}
	if len(flattened) == 0 {
		return nil, nil, false
	}

	variants := map[string][]any{}
	addProperties := func(object map[string]any) {
		rawProps, exists := object["properties"]
		if !exists || rawProps == nil {
			return
		}
		props, ok := rawProps.(map[string]any)
		if !ok {
			if converted, err := kitutil.Any2Type[map[string]any](rawProps); err == nil {
				props = converted
			}
		}
		for key, propVal := range props {
			existing := variants[key]
			if !slices.ContainsFunc(existing, func(other any) bool {
				return reflect.DeepEqual(other, propVal)
			}) {
				variants[key] = append(existing, propVal)
			}
		}
	}

	required := stringArray(params["required"])
	addProperties(params)
	for _, key := range flattened {
		var branchRequired []string
		first := true
		for _, item := range branchSlice(params[key]) {
			if branch, ok := item.(map[string]any); ok {
				addProperties(branch)
				branchNames := stringArray(branch["required"])
				switch {
				case key == "allOf":
					branchRequired = appendMissing(branchRequired, branchNames...)
				case first:
					branchRequired = branchNames
				default:
					branchRequired = slices.DeleteFunc(branchRequired, func(name string) bool {
						return !slices.Contains(branchNames, name)
					})
				}
			} else if key != "allOf" {
				branchRequired = nil
			}
			first = false
		}
		required = appendMissing(required, branchRequired...)
	}

	mergedProps := make(map[string]any, len(variants))
	for name, schemas := range variants {
		if len(schemas) == 1 {
			mergedProps[name] = schemas[0]
		} else {
			mergedProps[name] = map[string]any{"anyOf": schemas}
		}
	}

	out := make(map[string]any, len(params)+2)
	maps.Copy(out, params)
	for _, key := range flattened {
		delete(out, key)
	}
	out["type"] = "object"
	out["properties"] = mergedProps
	if len(required) == 0 {
		delete(out, "required")
	} else {
		out["required"] = required
	}
	return out, flattened, true
}

func branchSlice(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case []map[string]any:
		items := make([]any, len(v))
		for i, item := range v {
			items[i] = item
		}
		return items
	default:
		return nil
	}
}

func stringArray(value any) []string {
	var values []string
	switch items := value.(type) {
	case []any:
		for _, item := range items {
			if s, ok := item.(string); ok {
				values = appendMissing(values, s)
			}
		}
	case []string:
		values = appendMissing(values, items...)
	}
	return values
}

func appendMissing(values []string, items ...string) []string {
	for _, item := range items {
		if !slices.Contains(values, item) {
			values = append(values, item)
		}
	}
	return values
}
