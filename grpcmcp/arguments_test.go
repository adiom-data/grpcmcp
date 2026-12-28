package grpcmcp

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestDecodeIntegerArguments(t *testing.T) {
	desc := (&wrapperspb.Int64Value{}).ProtoReflect().Descriptor()
	for _, token := range []string{"42.000000000000001", "1e-400", "9007199254740993", "9.007199254740993e15", "1.0", "1e16"} {
		t.Run(token, func(t *testing.T) {
			// Direct handlers receive both the raw token and the SDK's float64.
			var req mcp.CallToolRequest
			if err := json.Unmarshal([]byte(`{"arguments":`+token+`}`), &req.Params); err != nil {
				t.Fatal(err)
			}
			var want wrapperspb.Int64Value
			wantErr := protojson.Unmarshal([]byte(token), &want)
			msg := dynamicpb.NewMessage(desc)
			err := decodeArguments(&req, msg, protojson.UnmarshalOptions{})
			if (err == nil) != (wantErr == nil) {
				t.Fatalf("decode error %v, ProtoJSON error %v", err, wantErr)
			}
			if got := msg.Get(desc.Fields().Get(0)).Int(); err == nil && got != want.Value {
				t.Errorf("decoded %d, want %d", got, want.Value)
			}
		})
	}
}

func TestDecodeJSONRawMessage(t *testing.T) {
	var req mcp.CallToolRequest
	req.Params.Arguments = json.RawMessage(`18446744073709551615`)
	desc := (&wrapperspb.UInt64Value{}).ProtoReflect().Descriptor()
	msg := dynamicpb.NewMessage(desc)
	if err := decodeArguments(&req, msg, protojson.UnmarshalOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := msg.Get(desc.Fields().Get(0)).Uint(); got != math.MaxUint64 {
		t.Errorf("decoded %d, want %d", got, uint64(math.MaxUint64))
	}
}
