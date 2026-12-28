package buf

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/structpb"
)

func requiredOptions() *descriptorpb.FieldOptions {
	options := &descriptorpb.FieldOptions{}
	proto.SetExtension(options, annotations.E_FieldBehavior, []annotations.FieldBehavior{
		annotations.FieldBehavior_IMMUTABLE,
		annotations.FieldBehavior_REQUIRED,
	})
	return options
}

func TestRequiredFieldNamesAndPresence(t *testing.T) {
	desc := testMessageDescriptor(t, []*descriptorpb.FieldDescriptorProto{
		{Name: proto.String("count"), Number: proto.Int32(1), Type: descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum(), Options: requiredOptions()},
		{Name: proto.String("is_enabled"), Number: proto.Int32(2), Type: descriptorpb.FieldDescriptorProto_TYPE_BOOL.Enum(), Options: requiredOptions()},
		{Name: proto.String("display_name"), JsonName: proto.String("user.name"), Number: proto.Int32(3), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), Options: requiredOptions()},
	})
	canonical := map[string]any{"count": 0, "is_enabled": false, "display_name": ""}
	aliases := map[string]any{"count": 0, "isEnabled": false, "user.name": ""}
	for _, opts := range [][]GeneratorOption{nil, {WithJSONNames()}} {
		schema := compileInput(t, desc, opts...)
		for _, args := range []map[string]any{canonical, aliases} {
			if err := schema.Validate(args); err != nil {
				t.Errorf("schema rejected %v: %v", args, err)
			}
			if err := ValidateRequired(desc, args); err != nil {
				t.Errorf("rejected %v: %v", args, err)
			}
		}
		for _, args := range []map[string]any{
			{},
			{"count": 0, "user.name": ""},
			{"count": 0, "display_name": "", "isEnabled": nil},
			{"count": 0, "is_enabled": true},
		} {
			if schema.Validate(args) == nil || ValidateRequired(desc, args) == nil {
				t.Errorf("expected schema and runtime to reject %v", args)
			}
		}
		for _, args := range []map[string]any{
			{"count": 1, "is_enabled": false, "isEnabled": false, "user.name": "a"},
			{"count": 1, "is_enabled": false, "user.name": "a", "userXname": "b"},
		} {
			if schema.Validate(args) == nil {
				t.Errorf("schema accepted duplicate spelling or unknown field in %v", args)
			}
		}
	}
	input := Generate(desc, WithStrict(), WithJSONNames())
	if got := input["required"].([]string); !slices.Equal(got, []string{"count", "isEnabled", "user.name"}) {
		t.Errorf("strict required fields = %v", got)
	}
	for name, value := range Generate(desc)["properties"].(map[string]any) {
		if _, ok := schemaMap(t, value, name)["default"]; ok {
			t.Errorf("required field %s has an implicit default", name)
		}
	}
}

func TestHiddenRequiredField(t *testing.T) {
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name: proto.String("hidden.proto"), Syntax: proto.String("proto2"),
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: proto.String("Input"),
			Field: []*descriptorpb.FieldDescriptorProto{{
				Name: proto.String("internal_id"), Number: proto.Int32(1),
				Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), Options: requiredOptions(),
			}},
		}},
		SourceCodeInfo: &descriptorpb.SourceCodeInfo{Location: []*descriptorpb.SourceCodeInfo_Location{{
			Path: []int32{4, 0, 2, 0}, Span: []int32{2, 0, 40}, LeadingComments: proto.String("jsonschema:hide"),
		}}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	desc := file.Messages().Get(0)
	strict := compileInput(t, desc, WithStrict())
	normal := compileInput(t, desc)
	for _, args := range []map[string]any{{}, {"internal_id": "a"}, {"internalId": "a"}} {
		if err := strict.Validate(args); (err == nil) != (len(args) == 0) {
			t.Errorf("strict schema should exclude the hidden field, args=%v: %v", args, err)
		}
		if err := normal.Validate(args); (err == nil) != (len(args) > 0) {
			t.Errorf("normal schema should require the hidden field, args=%v: %v", args, err)
		}
	}
}

func TestRequiredFieldShadowedByJSONName(t *testing.T) {
	desc := testMessageDescriptor(t, []*descriptorpb.FieldDescriptorProto{
		{Name: proto.String("record_id"), Number: proto.Int32(1), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), Options: requiredOptions()},
		{Name: proto.String("legacy"), JsonName: proto.String("record_id"), Number: proto.Int32(2), Type: descriptorpb.FieldDescriptorProto_TYPE_BOOL.Enum()},
	})
	schemas := []*jsonschema.Schema{compileInput(t, desc), compileInput(t, desc, WithJSONNames())}
	for _, input := range []string{
		`{"record_id":true}`,
		`{"record_id":true,"recordId":"abc"}`,
		`{"legacy":true,"recordId":"abc"}`,
	} {
		msg := dynamicpb.NewMessage(desc)
		if err := protojson.Unmarshal([]byte(input), msg); err != nil {
			t.Fatal(err)
		}
		present := msg.Has(desc.Fields().ByName("record_id"))
		var args map[string]any
		if err := json.Unmarshal([]byte(input), &args); err != nil {
			t.Fatal(err)
		}
		for _, schema := range schemas {
			if err := schema.Validate(args); (err == nil) != present {
				t.Errorf("schema validation for %s, want present=%v: %v", input, present, err)
			}
		}
		err := ValidateRequired(desc, args)
		if (err == nil) != present || (err != nil && !strings.Contains(err.Error(), "recordId")) {
			t.Errorf("presence check for %s decoded as %v: %v", input, msg, err)
		}
	}
}

func TestDuplicateJSONNameFallsBackToProtoName(t *testing.T) {
	desc := testMessageDescriptor(t, []*descriptorpb.FieldDescriptorProto{
		{Name: proto.String("legacy"), JsonName: proto.String("id"), Number: proto.Int32(1), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum()},
		{Name: proto.String("record_id"), JsonName: proto.String("id"), Number: proto.Int32(2), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), Options: requiredOptions()},
	})
	schema := compileInput(t, desc, WithJSONNames())
	args := map[string]any{"id": "legacy"}
	if schema.Validate(args) == nil || ValidateRequired(desc, args) == nil {
		t.Fatal("the shared JSON name satisfied both fields")
	}
	args["record_id"] = "current"
	if err := schema.Validate(args); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRequired(desc, args); err != nil {
		t.Fatal(err)
	}
}

func TestUnaddressableField(t *testing.T) {
	desc := testMessageDescriptor(t, []*descriptorpb.FieldDescriptorProto{
		{Name: proto.String("legacy"), JsonName: proto.String("id"), Number: proto.Int32(1), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum()},
		{Name: proto.String("id"), Number: proto.Int32(2), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), Options: requiredOptions()},
	})
	if _, err := GenerateInput(desc); err == nil || !strings.Contains(err.Error(), string(desc.FullName())+".id") {
		t.Errorf("expected a schema error naming the shadowed field, got %v", err)
	}
}

func TestRequiredEnumDiscardUnknown(t *testing.T) {
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Syntax: proto.String("proto3"), Name: proto.String("enum.proto"),
		EnumType: []*descriptorpb.EnumDescriptorProto{{
			Name: proto.String("Mode"),
			Value: []*descriptorpb.EnumValueDescriptorProto{
				{Name: proto.String("UNSPECIFIED"), Number: proto.Int32(0)},
				{Name: proto.String("ACTIVE"), Number: proto.Int32(1)},
			},
		}},
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: proto.String("Request"),
			Field: []*descriptorpb.FieldDescriptorProto{
				{Name: proto.String("mode"), Number: proto.Int32(1), TypeName: proto.String(".Mode"), Options: requiredOptions()},
				{Name: proto.String("other"), Number: proto.Int32(2), TypeName: proto.String(".Mode")},
			},
		}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	desc := file.Messages().Get(0)
	decoder := protojson.UnmarshalOptions{DiscardUnknown: true}
	for _, mode := range []any{"UNSPECIFIED", 0, "ACTIVE", 99, "TYPO"} {
		args := map[string]any{"mode": mode, "other": "TYPO"}
		data, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		if err := decoder.Unmarshal(data, dynamicpb.NewMessage(desc)); err != nil {
			t.Fatal(err)
		}
		err = ValidateRequired(desc, args)
		if (err != nil) != (mode == "TYPO") || (err != nil && !strings.Contains(err.Error(), "mode")) {
			t.Errorf("presence check for %s: %v", data, err)
		}
	}
}

func TestRequiredNestedMessages(t *testing.T) {
	child := func(name, typ string, n int32, repeated bool) *descriptorpb.FieldDescriptorProto {
		field := &descriptorpb.FieldDescriptorProto{
			Name: proto.String(name), Number: proto.Int32(n), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: proto.String(typ),
		}
		if repeated {
			field.Label = descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum()
		}
		return field
	}
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Syntax: proto.String("proto3"), Name: proto.String("nested.proto"), Package: proto.String("test"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: proto.String("Request"),
				Field: []*descriptorpb.FieldDescriptorProto{
					child("parent_node", ".test.Node", 1, false),
					child("nodes", ".test.Node", 2, true),
					child("by_key", ".test.Request.ByKeyEntry", 3, true),
					child("next", ".test.Request", 4, false),
					child("internal", ".test.Node", 5, false),
				},
				NestedType: []*descriptorpb.DescriptorProto{{
					Name: proto.String("ByKeyEntry"), Options: &descriptorpb.MessageOptions{MapEntry: proto.Bool(true)},
					Field: []*descriptorpb.FieldDescriptorProto{
						{Name: proto.String("key"), Number: proto.Int32(1), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum()},
						child("value", ".test.Node", 2, false),
					},
				}},
			},
			{
				Name: proto.String("Node"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{Name: proto.String("node_id"), Number: proto.Int32(1), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), Options: requiredOptions()},
					child("next", ".test.Node", 2, false),
				},
			},
		},
		SourceCodeInfo: &descriptorpb.SourceCodeInfo{Location: []*descriptorpb.SourceCodeInfo_Location{{
			Path: []int32{4, 0, 2, 4}, Span: []int32{6, 0, 40}, LeadingComments: proto.String("jsonschema:ignore"),
		}}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	desc := file.Messages().ByName("Request")
	schema := compileInput(t, desc)
	for _, tc := range []struct{ args, missing string }{
		{`{}`, ""},
		{`{"parentNode":{"node_id":"a"},"nodes":[{"nodeId":"b"}],"by_key":{"k":{"nodeId":"c"}}}`, ""},
		{`{"parentNode":{}}`, "parent_node.node_id"},
		{`{"nodes":[{"nodeId":"a"},{}]}`, "nodes[1].node_id"},
		{`{"byKey":{"k":{}}}`, `by_key["k"].node_id`},
		{`{"parent_node":{"node_id":"a","next":{}}}`, "parent_node.next.node_id"},
		{`{"next":{"parentNode":{}}}`, "next.parent_node.node_id"},
	} {
		var args map[string]any
		if err := json.Unmarshal([]byte(tc.args), &args); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(args); (err == nil) != (tc.missing == "") {
			t.Errorf("schema validation for %s, want missing %q, got %v", tc.args, tc.missing, err)
		}
		err := ValidateRequired(desc, args)
		if (err == nil) != (tc.missing == "") || (err != nil && !strings.Contains(err.Error(), fmt.Sprintf("%q", tc.missing))) {
			t.Errorf("presence check for %s, want missing %q, got %v", tc.args, tc.missing, err)
		}
	}

	// Middleware can supply an optional message omitted from the tool schema.
	args := map[string]any{"internal": map[string]any{"node_id": "a"}}
	if schema.Validate(args) == nil {
		t.Error("input schema accepted the ignored field")
	}
	if err := ValidateRequired(desc, args); err != nil {
		t.Fatal(err)
	}
	args["internal"] = map[string]any{}
	if err := ValidateRequired(desc, args); err == nil || !strings.Contains(err.Error(), "internal.node_id") {
		t.Errorf("expected missing internal.node_id, got %v", err)
	}
}

func TestRequiredValueAndList(t *testing.T) {
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Syntax: proto.String("proto3"), Name: proto.String("values.proto"),
		Dependency: []string{structpb.File_google_protobuf_struct_proto.Path()},
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: proto.String("Request"),
			Field: []*descriptorpb.FieldDescriptorProto{
				{Name: proto.String("data"), Number: proto.Int32(1), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
					TypeName: proto.String(".google.protobuf.Value"), Options: requiredOptions()},
				{Name: proto.String("items"), Number: proto.Int32(2), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
					Label: descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(), Options: requiredOptions()},
			},
		}},
	}, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	desc := file.Messages().Get(0)
	schema := compileInput(t, desc)
	for _, tc := range []struct {
		args  map[string]any
		valid bool
	}{
		{map[string]any{"data": false, "items": []any{}}, true},
		{map[string]any{"data": nil, "items": []any{}}, false},
		{map[string]any{"data": false}, false},
	} {
		if (schema.Validate(tc.args) == nil) != tc.valid || (ValidateRequired(desc, tc.args) == nil) != tc.valid {
			t.Errorf("expected schema and runtime to agree for %v, valid=%v", tc.args, tc.valid)
		}
	}
}
