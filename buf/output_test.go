package buf

import (
	"encoding/json"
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
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestGenerateOutput(t *testing.T) {
	required := &descriptorpb.FieldOptions{}
	proto.SetExtension(required, annotations.E_FieldBehavior, []annotations.FieldBehavior{annotations.FieldBehavior_REQUIRED})
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:       proto.String("output.proto"),
		Syntax:     proto.String("proto3"),
		Dependency: []string{"google/protobuf/timestamp.proto"},
		EnumType: []*descriptorpb.EnumDescriptorProto{{
			Name: proto.String("State"),
			Value: []*descriptorpb.EnumValueDescriptorProto{
				{Name: proto.String("UNKNOWN"), Number: proto.Int32(0)},
				{Name: proto.String("READY"), Number: proto.Int32(1)},
			},
		}},
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: proto.String("Node"),
			Field: []*descriptorpb.FieldDescriptorProto{
				{Name: proto.String("node_id"), Number: proto.Int32(1), Type: descriptorpb.FieldDescriptorProto_TYPE_UINT64.Enum(), Options: required},
				{Name: proto.String("created_at"), Number: proto.Int32(2), TypeName: proto.String(".google.protobuf.Timestamp")},
				{Name: proto.String("children"), Number: proto.Int32(3), TypeName: proto.String(".Node"), Label: descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum()},
				{Name: proto.String("labels"), Number: proto.Int32(4), TypeName: proto.String(".Node.LabelsEntry"), Label: descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum()},
				{Name: proto.String("state"), Number: proto.Int32(5), TypeName: proto.String(".State")},
				{Name: proto.String("score"), Number: proto.Int32(6), Type: descriptorpb.FieldDescriptorProto_TYPE_FLOAT.Enum()},
			},
			NestedType: []*descriptorpb.DescriptorProto{{
				Name:    proto.String("LabelsEntry"),
				Options: &descriptorpb.MessageOptions{MapEntry: proto.Bool(true)},
				Field: []*descriptorpb.FieldDescriptorProto{
					{Name: proto.String("key"), Number: proto.Int32(1), Type: descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum()},
					{Name: proto.String("value"), Number: proto.Int32(2), TypeName: proto.String(".Node")},
				},
			}},
		}},
	}, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	desc := file.Messages().Get(0)
	doc, err := GenerateOutput(desc)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var wireSchema any
	if err := json.Unmarshal(data, &wireSchema); err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("output.json", wireSchema); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("output.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		`{}`,
		`{"state":"READY","score":"NaN"}`,
		`{"state":99,"score":3.4028235e38}`,
		`{"nodeId":"18446744073709551615","createdAt":"2025-01-01T00:00:00Z","children":[{}],"labels":{"1":{"nodeId":"2"}}}`,
	} {
		msg := dynamicpb.NewMessage(desc)
		if err := protojson.Unmarshal([]byte(input), msg); err != nil {
			t.Fatal(err)
		}
		data, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		var output any
		if err := json.Unmarshal(data, &output); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(output); err != nil {
			t.Errorf("rejected ProtoJSON %s: %v", data, err)
		}
	}
	for _, output := range []any{
		map[string]any{"nodeId": "1"},
		map[string]any{"node_id": 1},
		map[string]any{"created_at": map[string]any{}},
		map[string]any{"children": []any{map[string]any{"node_id": false}}},
		map[string]any{"labels": map[string]any{"1": true}},
		map[string]any{"state": "INVALID"},
	} {
		if err := schema.Validate(output); err == nil {
			t.Errorf("accepted invalid output %v", output)
		}
	}
}

func TestGenerateOutputWellKnownTypes(t *testing.T) {
	for _, message := range []proto.Message{&timestamppb.Timestamp{}, &wrapperspb.Int64Value{}, &structpb.Value{}, &structpb.ListValue{}} {
		if schema, err := GenerateOutput(message.ProtoReflect().Descriptor()); err != nil || schema != nil {
			t.Errorf("GenerateOutput(%T) = %v, %v, want no schema", message, schema, err)
		}
	}
	if schema, err := GenerateOutput((&structpb.Struct{}).ProtoReflect().Descriptor()); err != nil || schema["type"] != jsObject {
		t.Errorf("GenerateOutput(Struct) = %v, %v, want object", schema, err)
	}
}
