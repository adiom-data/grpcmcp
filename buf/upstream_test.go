package buf

import (
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"
)

// Both the upstream oneof and the required field's aliases constrain the
// same nested object. Neither constraint should overwrite the other.
func TestRequiredAliasesAndOneofInNestedInput(t *testing.T) {
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Syntax: proto.String("proto3"), Name: proto.String("contact.proto"),
		MessageType: []*descriptorpb.DescriptorProto{
			{Name: proto.String("Request"), Field: []*descriptorpb.FieldDescriptorProto{{
				Name: proto.String("contact"), Number: proto.Int32(1), TypeName: proto.String(".Contact"),
				Options: &descriptorpb.FieldOptions{Deprecated: proto.Bool(true)},
			}}},
			{
				Name:      proto.String("Contact"),
				OneofDecl: []*descriptorpb.OneofDescriptorProto{{Name: proto.String("destination")}},
				Field: []*descriptorpb.FieldDescriptorProto{
					{Name: proto.String("owner_id"), Number: proto.Int32(1), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), Options: requiredOptions()},
					{Name: proto.String("email_address"), Number: proto.Int32(2), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), OneofIndex: proto.Int32(0)},
					{Name: proto.String("phone"), Number: proto.Int32(3), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), OneofIndex: proto.Int32(0)},
				},
			},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	request := file.Messages().ByName("Request")
	schema := compileInput(t, request)
	for _, tc := range []struct {
		contact map[string]any
		valid   bool
	}{
		{map[string]any{"owner_id": "1"}, true},
		{map[string]any{"ownerId": "1", "email_address": "a"}, true},
		{map[string]any{"emailAddress": "a"}, false},
		{map[string]any{"owner_id": "1", "ownerId": "2"}, false},
		{map[string]any{"ownerId": "1", "emailAddress": "a", "phone": "2"}, false},
	} {
		if err := schema.Validate(map[string]any{"contact": tc.contact}); (err == nil) != tc.valid {
			t.Errorf("contact %v, want valid=%v, got %v", tc.contact, tc.valid, err)
		}
	}
	properties := schemaMap(t, Generate(request)["properties"], "properties")
	if schemaMap(t, properties["contact"], "contact")["deprecated"] != true {
		t.Error("missing deprecation annotation on contact")
	}
}
