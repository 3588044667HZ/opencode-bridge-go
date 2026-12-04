module go-bridge

go 1.27.3

require (
	github.com/modelcontextprotocol/go-sdk v1.8.0
	golang.org/x/sys v0.41.0
)

// Local fork: omit false idempotentHint so tools/list matches the frozen
// bridge-v1 snapshot while retaining explicit readOnlyHint=false.
replace github.com/modelcontextprotocol/go-sdk => ./third_party/go-sdk

require (
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/segmentio/asm v1.1.3 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	golang.org/x/oauth2 v0.35.0 // indirect
	golang.org/x/sync v0.20.0 // indirect
	golang.org/x/time v0.15.0 // indirect
)
