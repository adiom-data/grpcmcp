package grpcmcp

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"

	"connectrpc.com/connect"
	"connectrpc.com/grpcreflect"
	"github.com/adiom-data/grpcmcp/buf"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"golang.org/x/net/http2"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

var protojsonMarshaller = protojson.MarshalOptions{UseProtoNames: true}

// ToolHeaderProvider provides headers for outbound backend gRPC requests.
type ToolHeaderProvider func(context.Context, mcp.CallToolRequest) (http.Header, error)

// Config configures an MCP server backed by a gRPC descriptor set.
type Config struct {
	ServerName  string
	Version     string
	BaseURL     string
	HTTPClient  connect.HTTPClient
	UseConnect  bool
	Descriptors *descriptorpb.FileDescriptorSet
	Services    []protoreflect.FullName
	Headers     ToolHeaderProvider
	String64    bool

	// RejectUnknownArguments rejects unknown protobuf fields and enum names
	// in tool arguments. By default, grpcmcp discards them. Discarded
	// values cannot satisfy required enum fields.
	RejectUnknownArguments bool
}

// StaticHeaders returns a ToolHeaderProvider that always returns the supplied
// headers. The returned headers are cloned for each call.
func StaticHeaders(headers http.Header) ToolHeaderProvider {
	return func(context.Context, mcp.CallToolRequest) (http.Header, error) {
		return headers.Clone(), nil
	}
}

// LoadDescriptorsFromFile loads a protobuf FileDescriptorSet from disk.
func LoadDescriptorsFromFile(path string) (*descriptorpb.FileDescriptorSet, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fds descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(b, &fds); err != nil {
		return nil, err
	}
	return &fds, nil
}

// LoadDescriptorsFromReflection loads a protobuf FileDescriptorSet from a gRPC
// server that has reflection enabled.
func LoadDescriptorsFromReflection(ctx context.Context, baseURL string, headers http.Header, useConnect bool) (*descriptorpb.FileDescriptorSet, error) {
	httpClient := http.DefaultClient
	if strings.HasPrefix(baseURL, "http://") {
		httpClient = insecureClient()
	}
	connectOpts := connectOptions(useConnect)

	all := map[string]*descriptorpb.FileDescriptorProto{}
	client := grpcreflect.NewClient(httpClient, baseURL, connectOpts...)
	stream := client.NewStream(ctx, grpcreflect.WithRequestHeaders(headers.Clone()))
	closed := false
	defer func() {
		if !closed {
			stream.Close()
		}
	}()
	names, err := stream.ListServices()
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		fileDescriptors, err := stream.FileContainingSymbol(name)
		if err != nil {
			return nil, err
		}
		for _, d := range fileDescriptors {
			all[d.GetName()] = d
		}
	}
	_, err = stream.Close()
	closed = true
	if err != nil {
		return nil, err
	}

	var ds []*descriptorpb.FileDescriptorProto
	seen := map[string]struct{}{}
	for _, d := range all {
		if err := topSort(d, all, seen, &ds); err != nil {
			return nil, err
		}
	}
	return &descriptorpb.FileDescriptorSet{File: ds}, nil
}

// NewServer builds an MCP server that exposes unary gRPC methods as tools.
func NewServer(cfg Config) (*server.MCPServer, error) {
	if cfg.Descriptors == nil || len(cfg.Descriptors.GetFile()) == 0 {
		return nil, fmt.Errorf("descriptors are required")
	}
	if cfg.Headers == nil {
		cfg.Headers = StaticHeaders(nil)
	}

	servicesMap := map[protoreflect.FullName]struct{}{}
	for _, service := range cfg.Services {
		servicesMap[service] = struct{}{}
	}

	httpClient := backendHTTPClient(cfg.BaseURL, cfg.HTTPClient)
	connectOpts := connectOptions(cfg.UseConnect)
	unmarshal := protojson.UnmarshalOptions{DiscardUnknown: !cfg.RejectUnknownArguments}
	var schemaOpts []buf.GeneratorOption
	if cfg.String64 {
		schemaOpts = append(schemaOpts, buf.WithStringOnly64BitIntegers())
	}

	srv := server.NewMCPServer(cfg.ServerName, cfg.Version)

	reg := new(protoregistry.Files)
	for _, f := range cfg.Descriptors.GetFile() {
		desc, err := protodesc.NewFile(f, reg)
		if err != nil {
			return nil, err
		}
		if _, err := reg.FindFileByPath(desc.Path()); err != nil {
			if err := reg.RegisterFile(desc); err != nil {
				return nil, err
			}
		}
		services := desc.Services()
		for i := range services.Len() {
			s := services.Get(i)
			if len(servicesMap) > 0 {
				if _, found := servicesMap[s.FullName()]; !found {
					continue
				}
			}
			methods := s.Methods()
			for j := range methods.Len() {
				m := methods.Get(j)
				if m.IsStreamingClient() || m.IsStreamingServer() {
					// Backend gRPC streaming methods are not exposed as MCP tools.
					continue
				}
				tool, err := newTool(m, schemaOpts...)
				if err != nil {
					return nil, fmt.Errorf("build tool for %s: %w", m.FullName(), err)
				}
				procedure := fmt.Sprintf("/%v/%v", s.FullName(), m.Name())
				c := connect.NewClient[dynamicpb.Message, dynamicpb.Message](httpClient, cfg.BaseURL+procedure, connect.WithSchema(m), connect.WithClientOptions(connectOpts...))
				srv.AddTool(tool, toolHandler(c, m.Input(), cfg.Headers, unmarshal, tool.RawOutputSchema != nil))
			}
		}
	}

	return srv, nil
}

func newTool(m protoreflect.MethodDescriptor, opts ...buf.GeneratorOption) (mcp.Tool, error) {
	input, err := buf.GenerateInput(m.Input(), opts...)
	if err != nil {
		return mcp.Tool{}, fmt.Errorf("input schema: %w", err)
	}
	rawInput, err := json.Marshal(input)
	if err != nil {
		return mcp.Tool{}, err
	}
	src := m.ParentFile().SourceLocations().ByDescriptor(m)
	var descriptions []string
	if src.LeadingComments != "" {
		descriptions = append(descriptions, strings.TrimSpace(src.LeadingComments))
	}
	if src.TrailingComments != "" {
		descriptions = append(descriptions, strings.TrimSpace(src.TrailingComments))
	}
	name := strings.ReplaceAll(fmt.Sprintf("%v__%v", m.Parent().FullName(), m.Name()), ".", "_")
	tool := mcp.NewToolWithRawSchema(name, strings.Join(descriptions, " | "), rawInput)
	methodOpts := m.Options().(*descriptorpb.MethodOptions)
	if methodOpts.GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS {
		tool.Annotations.ReadOnlyHint = proto.Bool(true)
	}

	output, err := buf.GenerateOutput(m.Output())
	if err != nil {
		return mcp.Tool{}, fmt.Errorf("output schema: %w", err)
	}
	if output != nil {
		tool.RawOutputSchema, err = json.Marshal(output)
		if err != nil {
			return mcp.Tool{}, err
		}
	}
	return tool, nil
}

func toolHandler(
	c *connect.Client[dynamicpb.Message, dynamicpb.Message],
	desc protoreflect.MessageDescriptor,
	headers ToolHeaderProvider,
	unmarshal protojson.UnmarshalOptions,
	structured bool,
) server.ToolHandlerFunc {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		msg := dynamicpb.NewMessage(desc)
		if err := decodeArguments(&request, msg, unmarshal); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		req := connect.NewRequest(msg)
		outboundHeaders, err := headers(ctx, request)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		addHeaders(req.Header(), outboundHeaders)
		resp, err := c.CallUnary(ctx, req)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		res, err := protojsonMarshaller.Marshal(resp.Msg)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if structured {
			return mcp.NewToolResultStructured(json.RawMessage(res), string(res)), nil
		}
		return mcp.NewToolResultText(string(res)), nil
	}
}

func addHeaders(dst http.Header, src http.Header) {
	for k, v := range src {
		if len(v) == 1 {
			dst.Set(k, v[0])
		} else {
			dst.Del(k)
			for _, v2 := range v {
				dst.Add(k, v2)
			}
		}
	}
}

func insecureClient() *http.Client {
	return &http.Client{
		Transport: &http2.Transport{
			AllowHTTP: true,
			DialTLS: func(network, addr string, _ *tls.Config) (net.Conn, error) {
				return net.Dial(network, addr)
			},
		},
	}
}

func backendHTTPClient(baseURL string, configured connect.HTTPClient) connect.HTTPClient {
	if configured != nil {
		return configured
	}
	if strings.HasPrefix(baseURL, "http://") {
		return insecureClient()
	}
	return http.DefaultClient
}

var responseInitializer = connect.WithResponseInitializer(func(spec connect.Spec, message any) error {
	if m, ok := message.(*dynamicpb.Message); ok {
		desc := spec.Schema.(protoreflect.MethodDescriptor)
		*m = *dynamicpb.NewMessage(desc.Output())
	}
	return nil
})

func connectOptions(useConnect bool) []connect.ClientOption {
	connectOpts := []connect.ClientOption{responseInitializer}
	if !useConnect {
		connectOpts = append(connectOpts, connect.WithGRPC())
	}
	return connectOpts
}

func topSort(d *descriptorpb.FileDescriptorProto, all map[string]*descriptorpb.FileDescriptorProto, seen map[string]struct{}, ds *[]*descriptorpb.FileDescriptorProto) error {
	if _, found := seen[d.GetName()]; found {
		return nil
	}
	seen[d.GetName()] = struct{}{}
	for _, dep := range d.GetDependency() {
		v, found := all[dep]
		if !found {
			return fmt.Errorf("descriptor %q depends on missing descriptor %q", d.GetName(), dep)
		}
		if err := topSort(v, all, seen, ds); err != nil {
			return err
		}
	}
	*ds = append(*ds, d)
	return nil
}
