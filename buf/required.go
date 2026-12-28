package buf

import (
	"fmt"
	"slices"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func isRequired(field protoreflect.FieldDescriptor) bool {
	behaviors := proto.GetExtension(field.Options(), annotations.E_FieldBehavior).([]annotations.FieldBehavior)
	return slices.Contains(behaviors, annotations.FieldBehavior_REQUIRED)
}

func (entry *msgSchema) requireField(field protoreflect.FieldDescriptor, schema map[string]any, names, required []string) []string {
	delete(schema, "default")
	// A singular Value otherwise accepts any JSON, including null.
	if !field.IsList() && field.Message() != nil && field.Message().FullName() == "google.protobuf.Value" {
		schema["not"] = map[string]any{"type": jsNull}
	}
	if len(names) == 1 {
		return append(required, names[0])
	}

	// Require exactly one spelling alongside Buf's existing oneof constraints.
	choices := make([]map[string]any, 0, len(names))
	for _, name := range names {
		choices = append(choices, map[string]any{"required": []string{name}})
	}
	allOf, _ := entry.schema["allOf"].([]map[string]any)
	entry.schema["allOf"] = append(allOf, map[string]any{"oneOf": choices})
	return required
}

// ValidateRequired checks google.api.field_behavior = REQUIRED after ProtoJSON
// decoding. It checks the JSON arguments for missing or null fields and enum
// names discarded by the decoder. Explicit zero values count as present.
func ValidateRequired(desc protoreflect.MessageDescriptor, arguments map[string]any) error {
	var g Generator
	return g.validateRequired(desc, arguments, "")
}

func (p *Generator) validateRequired(desc protoreflect.MessageDescriptor, value any, prefix string) error {
	args, ok := value.(map[string]any)
	if !ok {
		// Some well-known messages have non-object JSON representations.
		return nil
	}
	fields := desc.Fields()
	for i := range fields.Len() {
		field := fields.Get(i)
		required := isRequired(field)
		if !required && field.Message() == nil {
			continue
		}
		names := p.acceptedNames(field)
		if len(names) == 0 {
			return fmt.Errorf("no unambiguous ProtoJSON name for field %q", field.FullName())
		}
		name := names[0]
		v, found := args[name]
		if !found && len(names) > 1 {
			v = args[names[1]]
		}
		if required {
			if v == nil {
				return fmt.Errorf("missing required field %q", prefix+name)
			}
			// Permissive ProtoJSON decoding discards unknown enum names.
			if value, ok := v.(string); ok && field.Enum() != nil && field.Enum().Values().ByName(protoreflect.Name(value)) == nil {
				return fmt.Errorf("unknown enum name %q for required field %q", value, prefix+name)
			}
		}
		if v == nil || field.Message() == nil {
			continue
		}
		path := prefix + name
		switch {
		case field.IsMap():
			child := field.MapValue().Message()
			if child == nil {
				continue
			}
			entries, _ := v.(map[string]any)
			for key, item := range entries {
				if err := p.validateRequired(child, item, fmt.Sprintf("%s[%q].", path, key)); err != nil {
					return err
				}
			}
		case field.IsList():
			items, _ := v.([]any)
			for i, item := range items {
				if err := p.validateRequired(field.Message(), item, fmt.Sprintf("%s[%d].", path, i)); err != nil {
					return err
				}
			}
		default:
			if err := p.validateRequired(field.Message(), v, path+"."); err != nil {
				return err
			}
		}
	}
	return nil
}
