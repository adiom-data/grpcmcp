package buf

import "google.golang.org/protobuf/reflect/protoreflect"

// GenerateOutput describes ProtoJSON marshaled with UseProtoNames. It returns
// nil for well-known types whose JSON representation isn't always an object.
func GenerateOutput(desc protoreflect.MessageDescriptor) (map[string]any, error) {
	g := NewGenerator(WithStrict(), WithStringOnly64BitIntegers())
	g.output = true
	schema, err := g.mcpSchema(desc)
	if err != nil {
		return nil, err
	}
	if schema["type"] != jsObject {
		return nil, nil
	}
	return schema, nil
}

// Output fields can be omitted at their default values. Use Buf's field and
// reference generators without applying input validation or visibility rules.
func (p *Generator) generateOutputProperties(entry *msgSchema) error {
	fields := entry.desc.Fields()
	props := make(map[string]any, fields.Len())
	entry.schema["properties"] = props
	entry.schema["additionalProperties"] = entry.desc.ExtensionRanges().Len() > 0
	for i := range fields.Len() {
		field := fields.Get(i)
		schema := make(map[string]any)
		props[field.TextName()] = schema
		p.setDescription(field, schema)
		p.setDeprecated(field, schema)
		if field.IsMap() {
			// ProtoJSON always encodes map keys as strings.
			value := make(map[string]any)
			schema["type"] = jsObject
			schema["additionalProperties"] = value
			field, schema = field.MapValue(), value
		}
		if enum := field.Enum(); enum != nil {
			if field.IsList() {
				items := make(map[string]any)
				schema["type"], schema["items"] = jsArray, items
				schema = items
			}
			if enum.FullName() == "google.protobuf.NullValue" {
				schema["type"] = jsNull
			} else {
				// Unknown enum values are emitted as numbers.
				new(Generator).generateEnumValidation(field, true, nil, schema)
			}
			continue
		}
		if err := p.generateFieldValidation(entry, field, true, nil, schema); err != nil {
			return err
		}
	}
	return nil
}
