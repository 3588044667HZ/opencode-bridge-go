# Local go-sdk patch

Source: `github.com/modelcontextprotocol/go-sdk` v1.8.0.

Change: `mcp.ToolAnnotations.IdempotentHint` now uses `json:"idempotentHint,omitempty"`.

Reason: bridge-v1 freezes the tool annotations to `destructiveHint`,
`openWorldHint`, and `readOnlyHint` (see `specs/bridge-tools-v1.snapshot.json`).
The upstream SDK always emitted `"idempotentHint": false`, which made
`tools/list` differ from the frozen snapshot. Omitting only the false value
keeps the explicit `readOnlyHint: false` required by the snapshot and still
serializes a meaningful `idempotentHint` when it is true.

Everything else in the copied module is unmodified upstream v1.8.0 source,
excluding `_test.go` files.
