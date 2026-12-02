package server_test

import (
	"context"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xxnuo/mypc-mcp/internal/server"
)

func TestServerDefaultAllEightToolsAndFiltering(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	// Default: all 8 tools enabled (with explicit BaseDir)
	srv, err := server.New(server.Options{
		Version:                     "0.1.1",
		BaseDir:                     dir,
		DisableWorkspacePersistence: true,
	})
	if err != nil {
		t.Fatalf("server.New failed: %v", err)
	}

	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	initRes := cs.InitializeResult()
	if initRes == nil || !strings.Contains(initRes.Instructions, "mypc-mcp") || !strings.Contains(initRes.Instructions, "ALWAYS prioritize mypc-mcp tools") {
		t.Fatalf("unexpected InitializeResult.Instructions: %#v", initRes)
	}

	listRes, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}

	var got []string
	toolMap := make(map[string]*mcp.Tool, len(listRes.Tools))
	for _, tool := range listRes.Tools {
		got = append(got, tool.Name)
		toolMap[tool.Name] = tool
		if tool.Title == "" || tool.Annotations == nil {
			t.Fatalf("tool %s missing Title or Annotations", tool.Name)
		}
	}
	if !toolMap["read"].Annotations.ReadOnlyHint {
		t.Fatalf("expected read.Annotations.ReadOnlyHint == true")
	}
	if toolMap["bash"].Annotations.ReadOnlyHint {
		t.Fatalf("expected bash.Annotations.ReadOnlyHint == false")
	}
	if toolMap["workspace"].Annotations.ReadOnlyHint {
		t.Fatalf("expected workspace.Annotations.ReadOnlyHint == false")
	}

	sort.Strings(got)
	want := []string{"bash", "edit", "find", "grep", "ls", "read", "workspace", "write"}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}

	// Prompts check
	promptsRes, err := cs.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatalf("ListPrompts failed: %v", err)
	}
	if len(promptsRes.Prompts) != 1 || promptsRes.Prompts[0].Name != "use-mypc-tools" {
		t.Fatalf("unexpected prompts: %#v", promptsRes.Prompts)
	}
	promptRes, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{
		Name:      "use-mypc-tools",
		Arguments: map[string]string{"workspace": "/tmp/demo"},
	})
	if err != nil {
		t.Fatalf("GetPrompt failed: %v", err)
	}
	if len(promptRes.Messages) != 1 {
		t.Fatalf("expected 1 prompt message, got %d", len(promptRes.Messages))
	}
	tc, ok := promptRes.Messages[0].Content.(*mcp.TextContent)
	if !ok || !strings.Contains(tc.Text, "/tmp/demo") || !strings.Contains(tc.Text, "ALWAYS prioritize mypc-mcp tools") {
		t.Fatalf("unexpected prompt message content: %#v", promptRes.Messages[0].Content)
	}

	// Strict mode instructions check (BaseDir == "")
	srvStrict, err := server.New(server.Options{
		DisableWorkspacePersistence: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	stStrict, ctStrict := mcp.NewInMemoryTransports()
	if _, err := srvStrict.Connect(ctx, stStrict, nil); err != nil {
		t.Fatal(err)
	}
	csStrict, err := client.Connect(ctx, ctStrict, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer csStrict.Close()
	strictInstr := csStrict.InitializeResult().Instructions
	if !strings.Contains(strictInstr, "strict workspace handles") ||
		!strings.Contains(strictInstr, "REQUIRE a workspace ID") ||
		!strings.Contains(strictInstr, runtime.GOOS+"/"+runtime.GOARCH) {
		t.Fatalf("unexpected strict instructions: %q", strictInstr)
	}

	// Filtered: read-only subset
	enabled, err := server.ParseToolsFlag("read,grep,find,ls")
	if err != nil {
		t.Fatal(err)
	}
	srvRO, err := server.New(server.Options{
		BaseDir:                     dir,
		EnabledTools:                enabled,
		DisableWorkspacePersistence: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	st2, ct2 := mcp.NewInMemoryTransports()
	if _, err := srvRO.Connect(ctx, st2, nil); err != nil {
		t.Fatal(err)
	}
	cs2, err := client.Connect(ctx, ct2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs2.Close()

	listRO, err := cs2.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(listRO.Tools) != 4 {
		t.Fatalf("expected 4 read-only tools, got %d", len(listRO.Tools))
	}

	if _, err := server.ParseToolsFlag("read,nonexistent"); err == nil {
		t.Fatalf("expected error for unknown tool name")
	}
}
