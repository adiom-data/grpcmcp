# JSON Schema adapter

[Buf's JSON Schema generator](https://github.com/bufbuild/protoschema-plugins/blob/4f221a564bbc0bf7416e676528a92d96b3d6d88a/internal/protoschema/jsonschema/jsonschema.go)
lives in an internal Go package. We maintain a local copy in `jsonschema.go`.

## Local behavior

* `adapter.go` exposes the root properties directly to MCP clients. It uses
  Buf's bundler to collect nested and recursive schemas in local `$defs`.
  `GenerateInput` reports errors and `Generate` retains the original API.
* `required.go` adds `google.api.field_behavior = REQUIRED` to input schemas
  and checks presence at runtime. Both paths use Buf's `acceptedNames` with
  a guard for duplicate JSON names. We escape aliases only in regex patterns.
  Buf's unchanged `addOneOfConstraints` runs first, then we append required
  alias constraints to the same `allOf` array. `WithStrict()` excludes
  `jsonschema:hide` fields from both properties and required keys.
  The `jsonschema:ignore` and `jsonschema:hide` comments affect only the
  generated schema. Runtime checks still apply to fields supplied by middleware.
* `output.go` uses the same bundler for object-shaped ProtoJSON results.
  It allows omitted defaults, skips request validation rules, and handles
  map keys and enum values as emitted by ProtoJSON.
* The `--string64` option uses `WithStringOnly64BitIntegers` to describe 64-bit
  integers and their defaults as strings, including inside lists and maps.
* The generator uses package `buf`, appends trailing comments to descriptions,
  and fixes base64 padding when the input length is divisible by three.
  Float32 bounds use the same precision as the serializer. Protobuf durations
  are strings in seconds, so the ISO 8601 duration format does not apply.

## Updating

Compare the current copy with the pinned revision before refreshing it.
Run these commands from the grpcmcp root with a checkout of `bufbuild/protoschema-plugins`.

```sh
upstream=/path/to/protoschema-plugins
revision=4f221a564bbc0bf7416e676528a92d96b3d6d88a
file=internal/protoschema/jsonschema/jsonschema.go
git -C "$upstream" show "$revision:$file" | diff -u - buf/jsonschema.go
```

Review changes to the upstream file since that revision, reapply the local
behavior still needed, and update the pinned link and revision above.
Run `gofmt -w buf/*.go`, `go test ./...` and `go vet ./...`.
