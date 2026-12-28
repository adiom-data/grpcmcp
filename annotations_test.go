package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/adiom-data/grpcmcp/grpcmcp"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const lookup = "test_Records__Lookup"

func annotatedTestServer(t *testing.T, headers grpcmcp.ToolHeaderProvider) (*server.MCPServer, *recordingHTTPClient) {
	t.Helper()
	required := &descriptorpb.FieldOptions{}
	proto.SetExtension(required, annotations.E_FieldBehavior, []annotations.FieldBehavior{annotations.FieldBehavior_REQUIRED})
	method := func(name string, level *descriptorpb.MethodOptions_IdempotencyLevel) *descriptorpb.MethodDescriptorProto {
		return &descriptorpb.MethodDescriptorProto{
			Name:       proto.String(name),
			InputType:  proto.String(".test.Request"),
			OutputType: proto.String(".google.protobuf.Int64Value"),
			Options:    &descriptorpb.MethodOptions{IdempotencyLevel: level},
		}
	}
	file := &descriptorpb.FileDescriptorProto{
		Name:       proto.String("test.proto"),
		Package:    proto.String("test"),
		Syntax:     proto.String("proto3"),
		Dependency: []string{"google/protobuf/wrappers.proto", "google/api/field_behavior.proto"},
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: proto.String("Request"),
			Field: []*descriptorpb.FieldDescriptorProto{
				{
					Name: proto.String("record_id"), JsonName: proto.String("id"),
					Number: proto.Int32(1), Type: descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum(), Options: required,
				},
				{
					Name: proto.String("related"), Number: proto.Int32(2),
					Type: descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum(), Label: descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
				},
				{Name: proto.String("parent"), Number: proto.Int32(3), TypeName: proto.String(".test.Request")},
			},
		}},
		Service: []*descriptorpb.ServiceDescriptorProto{{
			Name: proto.String("Records"),
			Method: []*descriptorpb.MethodDescriptorProto{
				method("Lookup", descriptorpb.MethodOptions_NO_SIDE_EFFECTS.Enum()),
				method("Delete", descriptorpb.MethodOptions_IDEMPOTENT.Enum()),
				method("Get", nil),
			},
		}},
	}
	fd, err := protodesc.NewFile(file, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	input := fd.Messages().Get(0)
	backend := httptest.NewServer(connect.NewUnaryHandlerSimple("/test.Records/Lookup",
		func(_ context.Context, req *dynamicpb.Message) (*wrapperspb.Int64Value, error) {
			return wrapperspb.Int64(req.Get(input.Fields().Get(0)).Int()), nil
		},
		connect.WithRequestInitializer(func(_ connect.Spec, msg any) error {
			*msg.(*dynamicpb.Message) = *dynamicpb.NewMessage(input)
			return nil
		}),
	))
	t.Cleanup(backend.Close)
	httpClient := &recordingHTTPClient{client: http.DefaultClient}
	srv, err := grpcmcp.NewServer(grpcmcp.Config{
		BaseURL: backend.URL, UseConnect: true, HTTPClient: httpClient, Headers: headers,
		Descriptors: &descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{
			protodesc.ToFileDescriptorProto(descriptorpb.File_google_protobuf_descriptor_proto),
			protodesc.ToFileDescriptorProto(annotations.File_google_api_field_behavior_proto),
			protodesc.ToFileDescriptorProto(wrapperspb.File_google_protobuf_wrappers_proto),
			file,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv, httpClient
}

func TestAnnotatedTools(t *testing.T) {
	srv, httpClient := annotatedTestServer(t, nil)
	client := startInProcessClient(t, srv)
	list, err := client.ListTools(t.Context(), mcp.ListToolsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 3 {
		t.Fatalf("expected three tools, got %v", list.Tools)
	}
	var lookupTool mcp.Tool
	for _, tool := range list.Tools {
		hint := tool.Annotations.ReadOnlyHint
		if tool.Name == lookup {
			lookupTool = tool
			if hint == nil || !*hint {
				t.Error("NO_SIDE_EFFECTS method missing readOnlyHint")
			}
		} else if hint != nil {
			t.Errorf("unexpected readOnlyHint on %s", tool.Name)
		}
		if tool.OutputSchema.Type != "" {
			t.Errorf("unexpected output schema for scalar response on %s", tool.Name)
		}
	}
	// Compile the client's copy to check that local references survive tools/list.
	schema := compileToolSchema(t, lookupTool, "inputSchema")
	req := mcp.CallToolRequest{}
	req.Params.Name = lookup
	for _, args := range []map[string]any{{}, {"id": nil}, {"id": 1, "parent": map[string]any{}}} {
		assertSchemaInvalid(t, schema, args)
		req.Params.Arguments = args
		result, err := client.CallTool(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		text, err := toolResultText(result)
		if err != nil || !result.IsError || result.StructuredContent != nil || !strings.Contains(text, "record_id") {
			t.Fatalf("expected a tool error naming record_id, got %+v, %v", result, err)
		}
	}
	if calls := httpClient.calls.Load(); calls != 0 {
		t.Fatalf("invalid arguments triggered %d backend calls", calls)
	}
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"id": 0}, `"0"`},
		{map[string]any{"id": 1, "parent": map[string]any{"record_id": 2}}, `"1"`},
		{map[string]any{"record_id": int64(9007199254740993)}, `"9007199254740993"`},
	} {
		assertSchemaValid(t, schema, tc.args)
		req.Params.Arguments = tc.args
		result, err := client.CallTool(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		text, err := toolResultText(result)
		if err != nil || result.IsError || result.StructuredContent != nil || text != tc.want {
			t.Fatalf("expected text-only %s, got %+v, %v", tc.want, result, err)
		}
	}
}

func TestArgumentEditsPreserveUnchangedIDs(t *testing.T) {
	srv, _ := annotatedTestServer(t, func(_ context.Context, req mcp.CallToolRequest) (http.Header, error) {
		var args struct{ Related []int64 }
		if err := req.BindArguments(&args); err != nil {
			return nil, err
		}
		if len(args.Related) != 1 || args.Related[0] != 9007199254740993 {
			return nil, fmt.Errorf("unchanged ID lost precision: %v", args.Related)
		}
		return nil, nil
	})
	hooks := new(server.Hooks)
	hooks.AddBeforeCallTool(func(_ context.Context, _ any, req *mcp.CallToolRequest) {
		req.GetArguments()["record_id"] = 42
	})
	server.WithHooks(hooks)(srv)
	client := startInProcessClient(t, srv)

	for _, mode := range []string{"before hook", "direct handler"} {
		t.Run(mode, func(t *testing.T) {
			var req mcp.CallToolRequest
			if err := json.Unmarshal([]byte(`{"arguments":{"record_id":7,"related":[9007199254740993]}}`), &req.Params); err != nil {
				t.Fatal(err)
			}
			req.Params.Name = lookup
			call := client.CallTool
			if mode == "direct handler" {
				req.GetArguments()["record_id"] = 42
				call = srv.GetTool(lookup).Handler
			}
			result, err := call(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if text, err := toolResultText(result); err != nil || result.IsError || text != `"42"` {
				t.Fatalf("expected backend to receive record_id 42, got %s, %v", text, err)
			}
		})
	}
}

func TestBeforeCallToolClearsArguments(t *testing.T) {
	srv, backend := annotatedTestServer(t, nil)
	hooks := new(server.Hooks)
	hooks.AddBeforeCallTool(func(_ context.Context, _ any, req *mcp.CallToolRequest) {
		req.Params.Arguments = nil
	})
	server.WithHooks(hooks)(srv)
	var req mcp.CallToolRequest
	req.Params.Name = lookup
	req.Params.Arguments = map[string]any{"record_id": 7}
	result, err := startInProcessClient(t, srv).CallTool(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	text, err := toolResultText(result)
	if err != nil || !result.IsError || !strings.Contains(text, "record_id") || backend.calls.Load() != 0 {
		t.Fatalf("expected missing record_id before backend call, got %s, %v", text, err)
	}
}

func TestToolMiddlewareArguments(t *testing.T) {
	const large = int64(9007199254740993)
	srv, backend := annotatedTestServer(t, func(_ context.Context, req mcp.CallToolRequest) (http.Header, error) {
		var args struct {
			ID      int64   `json:"record_id"`
			Related []int64 `json:"related"`
		}
		if err := json.Unmarshal(req.Params.RawArguments, &args); err != nil {
			return nil, err
		}
		if args.ID != 42 || len(args.Related) != 1 || args.Related[0] != large {
			return nil, fmt.Errorf("header provider received stale or rounded arguments: %+v", args)
		}
		return nil, nil
	})
	srv.Use(func(next server.ToolHandlerFunc) server.ToolHandlerFunc {
		return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var ids struct{ Related []int64 }
			if err := req.BindArguments(&ids); err != nil {
				return nil, err
			}
			args := req.GetArguments()
			if _, ok := args["id"]; ok {
				delete(args, "id")
			} else {
				args["record_id"] = 42
			}
			if len(ids.Related) > 1 {
				args["related"] = ids.Related[1:]
			}
			if _, ok := args["parent"]; ok {
				args["parent"] = struct{}{}
			}
			return next(ctx, req)
		}
	})
	client := startInProcessClient(t, srv)
	for _, tc := range []struct {
		name    string
		args    map[string]any
		missing string
	}{
		{"insert", map[string]any{"related": []int64{large}}, ""},
		{"replace", map[string]any{"record_id": 7, "related": []int64{large}}, ""},
		// Both IDs round to the same float64. Only the second must survive.
		{"remove first related ID", map[string]any{"record_id": 42, "related": []int64{large - 1, large}}, ""},
		{"delete", map[string]any{"id": 7}, "record_id"},
		{"replace parent with Go struct", map[string]any{"parent": map[string]any{"id": 7}}, "parent.record_id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := backend.calls.Load()
			req := mcp.CallToolRequest{}
			req.Params.Name = lookup
			req.Params.Arguments = tc.args
			result, err := client.CallTool(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			text, err := toolResultText(result)
			if err != nil || result.IsError != (tc.missing != "") {
				t.Fatalf("unexpected result %+v, %v", result, err)
			}
			if tc.missing != "" {
				if backend.calls.Load() != calls || !strings.Contains(text, tc.missing) {
					t.Fatalf("expected required field error before backend call, got %s", text)
				}
			} else if text != `"42"` {
				t.Fatalf("backend returned record_id %s, want 42", text)
			}
		})
	}
}
