package buf

import (
	"fmt"
	"maps"
	"regexp"
	"strings"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Generate returns the input schema, or an empty schema if generation fails.
func Generate(input protoreflect.MessageDescriptor, opts ...GeneratorOption) map[string]any {
	schema, err := GenerateInput(input, opts...)
	if err != nil {
		return map[string]any{}
	}
	return schema
}

// GenerateInput exposes the root properties directly to MCP and bundles all
// referenced messages so clients never need to fetch another schema.
func GenerateInput(input protoreflect.MessageDescriptor, opts ...GeneratorOption) (map[string]any, error) {
	return NewGenerator(opts...).mcpSchema(input)
}

func (g *Generator) mcpSchema(desc protoreflect.MessageDescriptor) (map[string]any, error) {
	g.bundle = true
	root, err := g.generate(desc)
	if err != nil {
		return nil, err
	}

	// A recursive reference can put root.schema in $defs. Attach the
	// definitions to a separate map to keep the result JSON-serializable.
	schema := maps.Clone(root.schema)
	delete(schema, "$schema")
	delete(schema, "$id")
	delete(schema, "title")
	if len(root.refs) > 0 {
		defs := make(map[string]any)
		for ref := range root.refs {
			g.bundleReferences(ref, defs)
		}
		schema["$defs"] = defs
	}
	return schema, nil
}

// WithStringOnly64BitIntegers restricts 64-bit integers to ProtoJSON strings.
func WithStringOnly64BitIntegers() GeneratorOption {
	return func(g *Generator) { g.string64 = true }
}

func (p *Generator) generateString64(field protoreflect.FieldDescriptor, hasImplicitPresence bool, rules *validate.FieldRules, schema map[string]any) bool {
	switch field.Kind() {
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		schema["pattern"] = "^-?[0-9]+$"
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		schema["pattern"] = "^[0-9]+$"
	default:
		return false
	}
	schema["type"] = jsString
	if !p.strict && p.hasImplicitDefault(field, hasImplicitPresence, rules) {
		schema["default"] = fmt.Sprint(field.Default().Interface())
	}
	return true
}

// When another field owns this JSON name, the protobuf spelling is usable
// only if it doesn't also resolve to a different field's JSON name.
func unshadowedProtoName(field protoreflect.FieldDescriptor) []string {
	name := field.TextName()
	if field.ContainingMessage().Fields().ByJSONName(name) != nil {
		return nil
	}
	return []string{name}
}

// Custom json_name values are literal keys, even when used in patternProperties.
func aliasPattern(aliases []string) string {
	escaped := make([]string, len(aliases))
	for i, name := range aliases {
		escaped[i] = regexp.QuoteMeta(name)
	}
	return "^(" + strings.Join(escaped, "|") + ")$"
}
