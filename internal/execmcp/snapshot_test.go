package execmcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var implementedExecTools = []string{"bash", "exec", "read_output"}

func TestExecToolSurfaceMatchesSnapshot(t *testing.T) {
	snapshot := loadToolSnapshot(t)
	session := newTestSession(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	actual := make(map[string]map[string]any, len(result.Tools))
	for _, tool := range result.Tools {
		data, err := json.Marshal(tool)
		if err != nil {
			t.Fatal(err)
		}
		var value map[string]any
		if err := json.Unmarshal(data, &value); err != nil {
			t.Fatal(err)
		}
		actual[tool.Name] = value
	}
	if len(actual) != len(implementedExecTools) {
		t.Fatalf("expected %d tools, got %d", len(implementedExecTools), len(actual))
	}
	for _, name := range implementedExecTools {
		got := actual[name]
		want := snapshot[name]
		if got["name"] != want["name"] || got["title"] != want["title"] {
			t.Fatalf("%s metadata mismatch: got %v want %v", name, got, want)
		}
		gotAnnotations, _ := got["annotations"].(map[string]any)
		wantAnnotations, _ := want["annotations"].(map[string]any)
		if !reflect.DeepEqual(gotAnnotations, wantAnnotations) {
			t.Fatalf("%s annotations mismatch: got %v want %v", name, gotAnnotations, wantAnnotations)
		}
		if !reflect.DeepEqual(got["inputSchema"], want["inputSchema"]) {
			t.Fatalf("%s inputSchema mismatch:\n got: %#v\nwant: %#v", name, got["inputSchema"], want["inputSchema"])
		}
	}
}

func loadToolSnapshot(t *testing.T) map[string]map[string]any {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate snapshot test source")
	}
	path := filepath.Join(filepath.Dir(file), "..", "..", "specs", "bridge-tools-v3.snapshot.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		ContractVersion string           `json:"contractVersion"`
		Tools           []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if raw.ContractVersion != "bridge-v3" {
		t.Fatalf("unexpected contract version %q", raw.ContractVersion)
	}
	tools := make(map[string]map[string]any, len(raw.Tools))
	for _, tool := range raw.Tools {
		name, _ := tool["name"].(string)
		if name == "" {
			t.Fatalf("snapshot tool has no name: %#v", tool)
		}
		tools[name] = tool
	}
	return tools
}

func newTestSession(t *testing.T, options ...*mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	service := newTestService(t)
	server := mcp.NewServer(&mcp.Implementation{Name: "exec-test", Version: "0"}, nil)
	Register(server, service)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	var clientOptions *mcp.ClientOptions
	if len(options) > 0 {
		clientOptions = options[0]
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "exec-client", Version: "0"}, clientOptions)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = clientSession.Close()
		_ = serverSession.Close()
	})
	return clientSession
}
