package grpcmcp

import (
	"encoding/json"

	"github.com/adiom-data/grpcmcp/buf"
	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/dynamicpb"
)

// Bind once so ProtoJSON, required-field checks and headers see the same edits.
func decodeArguments(req *mcp.CallToolRequest, msg *dynamicpb.Message, unmarshal protojson.UnmarshalOptions) error {
	var raw json.RawMessage
	if req.Params.Arguments == nil {
		raw = json.RawMessage(`{}`)
	} else if err := req.BindArguments(&raw); err != nil {
		return err
	}
	if err := unmarshal.Unmarshal(raw, msg); err != nil {
		return err
	}
	req.Params.RawArguments = raw

	// Inspect the JSON keys because protobuf can drop explicit zero values.
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	fields, _ := value.(map[string]any)
	return buf.ValidateRequired(msg.Descriptor(), fields)
}
