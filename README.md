# grpcmcp

A simple MCP server that will proxy to a grpc backend based on a provided descriptors file or using reflection.

## Quick Start

1. Install the binary: `go install .` or `go install github.com/adiom-data/grpcmcp` Ensure the go bin directory is in your PATH.

2. In a terminal, run the example grpc server `go run example/main.go`. This will start a grpc health service on port 8090 with server reflection enabled. Note that this runs on the default port that grpcmcp will connect to.

3. **Streamable HTTP Transport** In another terminal, run `grpcmcp --hostport=localhost:3000 --reflect`. Specifying `hostport` will use Streamable HTTP by default. The MCP endpoint will be served at `http://localhost:3000/mcp`.

4. **Legacy SSE Transport** For older clients, run `grpcmcp --hostport=localhost:3000 --transport=sse --reflect`. The SSE endpoint will be served at `http://localhost:3000/sse`.

5. **STDIN Transport** Set up the MCP config. e.g.
```
"grpcmcp": {
    "command": "grpcmcp",
    "args": ["--reflect"]
}
```

## Options / Features

`grpcmcp --help` for a full list of options.

* `hostport` string - When set, serve MCP over HTTP, and use this as the server host:port.

* `transport` string - Transport to use when `hostport` is set. Defaults to `http` for Streamable HTTP at `/mcp`. Set to `sse` for the legacy SSE transport at `/sse`.

* `descriptors` string - Specify the protobuf descriptor set generated with `buf build -o protos.pb` or `protoc --include_imports --descriptor_set_out=protos.pb ...`. Include dependencies such as `google/api/field_behavior.proto` when using annotations.

* `reflect` - If set, use reflection to retrieve gRPC endpoints instead of descriptor file.

* `url` string - Specify the url of the backend server.

* `services` string - Comma separated list of fully qualified gRPC service names to filter.

* `bearer` string - Token to attach in an `Authorization: Bearer` header.

* `bearer-env` string - Environment variable for token to attach in an `Authorization: Bearer` header. Overrides `bearer`.

* `header` string (repeatable) - Headers to add in `Key: Value` format.

* `string64` - Expose 64-bit protobuf integer fields as strings only in input schemas to avoid precision loss in JavaScript clients. By default, input schemas allow either numbers or strings.

* `reject-unknown-arguments` - Reject unknown protobuf fields and enum names before calling the backend. By default, grpcmcp discards them, subject to the required-field checks below. Input schemas always disallow unknown fields. In Go, set `grpcmcp.Config{RejectUnknownArguments: true}` to enable rejection.

## How protobuf methods map to tools

grpcmcp currently exposes unary gRPC methods as MCP tools. Backend gRPC client-streaming, server-streaming, and bidi-streaming methods are skipped. This is separate from MCP transports: Streamable HTTP and legacy SSE are supported for client connections to grpcmcp.

* **Inputs.** Schemas prefer protobuf field names. Callers may also supply the ProtoJSON name, including a custom `json_name`. For example, supply either `record_id` or `recordId`, never both for the same field. If one field's JSON name matches another field's protobuf name, ProtoJSON gives the JSON name precedence. The schema shows the remaining usable name for the other field.
* **Required fields.** Fields annotated with `(google.api.field_behavior) = REQUIRED` must be present and non-null. grpcmcp checks the supplied keys before calling the backend, including inside nested messages, list elements and map values. Explicit `false`, `0`, empty strings and empty collections count as present. An unknown enum name cannot satisfy a required enum field, even in permissive mode. The backend remains responsible for value constraints.
* **Read-only methods.** Only `option idempotency_level = NO_SIDE_EFFECTS;` sets MCP's `readOnlyHint` to true. The hint stays unset for `IDEMPOTENT` and unannotated methods.
* **Results.** Methods whose responses always encode as JSON objects advertise an `outputSchema` and return `structuredContent` alongside the existing JSON text. Both use protobuf field names and encode 64-bit integers as strings. Types that can encode as non-objects, such as `Timestamp`, wrapper types, `ListValue` and `Value`, retain text-only results.

## Library Usage

grpcmcp can also be embedded as a Go library. The library accepts a descriptor set directly, so applications can decide how to load descriptors and how to wrap the MCP HTTP handler.

```go
descriptors, err := grpcmcp.LoadDescriptorsFromReflection(ctx, backendURL, headers, false)
if err != nil {
    return err
}

srv, err := grpcmcp.NewServer(grpcmcp.Config{
    ServerName:  "gRPC MCP Server",
    Version:     "1.0.0",
    BaseURL:     backendURL,
    Descriptors: descriptors,
    Headers:     grpcmcp.StaticHeaders(headers),
})
if err != nil {
    return err
}

handler := server.NewStreamableHTTPServer(srv)
```

To route backend calls through a custom transport, provide `HTTPClient`. For example, an embedded application can use an in-memory HTTP transport such as `go.akshayshah.org/memhttp` by passing the in-memory server's URL and client:

```go
backend, err := memhttp.New(backendHandler)
if err != nil {
    return err
}
defer backend.Close()

srv, err := grpcmcp.NewServer(grpcmcp.Config{
    BaseURL:     backend.URL(),
    HTTPClient:  backend.Client(),
    Descriptors: descriptors,
})
```

For dynamic backend auth, provide a `ToolHeaderProvider`. The full `mcp.CallToolRequest` is available, including inbound HTTP headers supplied by supported MCP transports.

```go
srv, err := grpcmcp.NewServer(grpcmcp.Config{
    BaseURL:     backendURL,
    Descriptors: descriptors,
    Headers: func(ctx context.Context, req mcp.CallToolRequest) (http.Header, error) {
        h := make(http.Header)
        h.Set("Authorization", req.Header.Get("Authorization"))
        return h, nil
    },
})
```

Inbound MCP authentication should be handled by wrapping the HTTP handler with standard Go middleware. Outbound backend authentication is controlled by the configured header provider.

### Tool arguments

grpcmcp uses mcp-go's `BindArguments` to preserve the original precision of unmodified numbers and apply middleware edits before validation, header generation and the backend call.

In hooks and middleware, `req.GetArguments()` exposes JSON numbers as `float64`, which can round large IDs. When filtering or reordering IDs, bind them to `[]json.RawMessage` to preserve each value exactly, whether it arrives as a number or a quoted string. This middleware example removes the first ID.

```go
var args struct {
    IDs []json.RawMessage `json:"ids"`
}
if err := req.BindArguments(&args); err != nil {
    return nil, err
}
if len(args.IDs) > 0 {
    req.GetArguments()["ids"] = args.IDs[1:]
}
```

When calling a tool handler directly, pass JSON through `req.Params.Arguments = json.RawMessage(payload)`. Setting only `RawArguments` leaves the request empty.
