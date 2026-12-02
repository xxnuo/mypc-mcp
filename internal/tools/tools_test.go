package tools_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xxnuo/mypc-mcp/internal/server"
)

func connectTestClientWithOpts(t *testing.T, opts server.Options) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	if opts.Version == "" {
		opts.Version = "test"
	}
	if opts.ShellMode == "" {
		opts.ShellMode = "builtin"
	}
	srv, err := server.New(opts)
	if err != nil {
		t.Fatalf("server.New failed: %v", err)
	}

	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatalf("srv.Connect failed: %v", err)
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client.Connect failed: %v", err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
	})
	return cs
}

func connectTestClient(t *testing.T, baseDir string, enabled ...string) *mcp.ClientSession {
	t.Helper()
	return connectTestClientWithOpts(t, server.Options{
		BaseDir:                     baseDir,
		EnabledTools:                enabled,
		DisableWorkspacePersistence: true,
	})
}

func callToolText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("CallTool(%s) protocol error: %v", name, err)
	}
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String(), res.IsError
}

func TestReadTool(t *testing.T) {
	dir := t.TempDir()
	cs := connectTestClient(t, dir)

	// Text pagination and offset/limit
	var lines []string
	for i := 1; i <= 2050; i++ {
		lines = append(lines, "line-"+string(rune('0'+(i%10))))
	}
	if err := os.WriteFile(filepath.Join(dir, "long.txt"), []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}

	txt, isErr := callToolText(t, cs, "read", map[string]any{"path": "long.txt"})
	if isErr {
		t.Fatalf("unexpected error: %s", txt)
	}
	if !strings.Contains(txt, "[Showing lines 1-2000 of 2050. Use offset=2001 to continue.]") {
		t.Fatalf("expected 2000-line truncation notice, got tail: %q", txt[max(0, len(txt)-120):])
	}

	txt, isErr = callToolText(t, cs, "read", map[string]any{"path": "long.txt", "offset": 2001, "limit": 10})
	if isErr {
		t.Fatalf("unexpected error: %s", txt)
	}
	if !strings.Contains(txt, "[40 more lines in file. Use offset=2011 to continue.]") {
		t.Fatalf("expected user-limit continuation notice, got: %q", txt)
	}

	// Single line exceeding 50KB notice
	bigLine := strings.Repeat("a", 60*1024)
	if err := os.WriteFile(filepath.Join(dir, "bigline.txt"), []byte(bigLine), 0o644); err != nil {
		t.Fatal(err)
	}
	txt, isErr = callToolText(t, cs, "read", map[string]any{"path": "bigline.txt"})
	if isErr {
		t.Fatalf("unexpected error: %s", txt)
	}
	if !strings.Contains(txt, "exceeds 50.0KB limit") {
		t.Fatalf("expected single-line byte limit notice, got: %q", txt)
	}

	// Binary rejection
	if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{0x01, 0x00, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	txt, isErr = callToolText(t, cs, "read", map[string]any{"path": "bin.dat"})
	if !isErr || !strings.Contains(txt, "Cannot read binary file") {
		t.Fatalf("expected binary rejection error, got isErr=%v text=%q", isErr, txt)
	}

	// Image attachment
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dot.png"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "read",
		Arguments: map[string]any{"path": "@dot.png"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || len(res.Content) != 2 {
		t.Fatalf("expected text + image content, got isErr=%v len=%d", res.IsError, len(res.Content))
	}
	ic, ok := res.Content[1].(*mcp.ImageContent)
	if !ok || ic.MIMEType != "image/png" || len(ic.Data) == 0 {
		t.Fatalf("unexpected ImageContent: %#v", res.Content[1])
	}
}

func TestWriteAndEditTool(t *testing.T) {
	dir := t.TempDir()
	cs := connectTestClient(t, dir)

	// Write nested file
	txt, isErr := callToolText(t, cs, "write", map[string]any{
		"path":    "sub/dir/sample.txt",
		"content": "\xEF\xBB\xBFline1\r\nline2   \r\n‘quoted’\r\nline4\r\n",
	})
	if isErr {
		t.Fatalf("write failed: %s", txt)
	}

	// Single edit via legacy oldText/newText preserving CRLF + BOM
	txt, isErr = callToolText(t, cs, "edit", map[string]any{
		"path":    "sub/dir/sample.txt",
		"oldText": "line1",
		"newText": "LINE1",
	})
	if isErr || !strings.Contains(txt, "-line1") || !strings.Contains(txt, "+LINE1") {
		t.Fatalf("single edit failed: isErr=%v text=%q", isErr, txt)
	}

	// Multi-edit + fuzzy match (smart quotes + trailing spaces)
	txt, isErr = callToolText(t, cs, "edit", map[string]any{
		"path": "sub/dir/sample.txt",
		"edits": []map[string]string{
			{"oldText": "line2", "newText": "LINE2"},
			{"oldText": "'quoted'", "newText": "\"double\""},
		},
	})
	if isErr {
		t.Fatalf("multi fuzzy edit failed: %s", txt)
	}

	gotBytes, err := os.ReadFile(filepath.Join(dir, "sub/dir/sample.txt"))
	if err != nil {
		t.Fatal(err)
	}
	want := "\xEF\xBB\xBFLINE1\r\nLINE2\r\n\"double\"\r\nline4\r\n"
	if string(gotBytes) != want {
		t.Fatalf("edited content mismatch:\ngot:  %q\nwant: %q", string(gotBytes), want)
	}

	// Duplicate, overlap, and no-op errors
	_, isErr = callToolText(t, cs, "write", map[string]any{
		"path":    "dup.txt",
		"content": "foo\nbar\nfoo\n",
	})
	if isErr {
		t.Fatal("write dup.txt failed")
	}
	txt, isErr = callToolText(t, cs, "edit", map[string]any{
		"path":    "dup.txt",
		"oldText": "foo",
		"newText": "baz",
	})
	if !isErr || !strings.Contains(txt, "2 occurrences") {
		t.Fatalf("expected duplicate error, got isErr=%v text=%q", isErr, txt)
	}

	txt, isErr = callToolText(t, cs, "edit", map[string]any{
		"path": "dup.txt",
		"edits": []map[string]string{
			{"oldText": "foo\nbar", "newText": "x"},
			{"oldText": "bar\nfoo", "newText": "y"},
		},
	})
	if !isErr || !strings.Contains(txt, "overlap") {
		t.Fatalf("expected overlap error, got isErr=%v text=%q", isErr, txt)
	}

	txt, isErr = callToolText(t, cs, "edit", map[string]any{
		"path":    "dup.txt",
		"oldText": "bar",
		"newText": "bar",
	})
	if !isErr || !strings.Contains(txt, "No changes") && !strings.Contains(txt, "no changes") {
		t.Fatalf("expected no-change error, got isErr=%v text=%q", isErr, txt)
	}
}

func TestBashTool(t *testing.T) {
	dir := t.TempDir()
	cs := connectTestClient(t, dir)

	// Pure Go bash pipelines, vars, subshells, cwd
	sub := filepath.Join(dir, "work")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	txt, isErr := callToolText(t, cs, "bash", map[string]any{
		"command": `X=hello; echo "$X world" | tr 'a-z' 'A-Z'; pwd`,
		"cwd":     "work",
	})
	if isErr {
		t.Fatalf("bash failed: %s", txt)
	}
	if !strings.Contains(txt, "HELLO WORLD") || !strings.Contains(txt, "work") {
		t.Fatalf("unexpected bash output: %q", txt)
	}

	// Non-zero exit returns IsError=true
	txt, isErr = callToolText(t, cs, "bash", map[string]any{
		"command": "echo oops >&2; exit 42",
	})
	if !isErr || !strings.Contains(txt, "Command exited with code 42") || !strings.Contains(txt, "oops") {
		t.Fatalf("expected exit 42 error, got isErr=%v text=%q", isErr, txt)
	}

	// Tail truncation >2000 lines + temp file saved
	txt, isErr = callToolText(t, cs, "bash", map[string]any{
		"command": "i=1; while [ $i -le 2050 ]; do echo line-$i; i=$((i+1)); done",
	})
	if isErr {
		t.Fatalf("bash loop failed: %s", txt)
	}
	if !strings.Contains(txt, "[Showing lines 51-2050 of 2050. Full output: ") {
		t.Fatalf("expected tail truncation notice with temp path, got tail: %q", txt[max(0, len(txt)-200):])
	}
	// Clean up temp log generated by bash truncation test.
	if idx := strings.Index(txt, "Full output: "); idx >= 0 {
		rest := txt[idx+len("Full output: "):]
		if end := strings.Index(rest, "]"); end >= 0 {
			_ = os.Remove(strings.TrimSpace(rest[:end]))
		}
	}

	// Timeout cancellation
	txt, isErr = callToolText(t, cs, "bash", map[string]any{
		"command": "sleep 5",
		"timeout": 1,
	})
	if !isErr || !strings.Contains(txt, "timed out") {
		t.Fatalf("expected timeout error, got isErr=%v text=%q", isErr, txt)
	}
}

func TestGrepFindLsTools(t *testing.T) {
	dir := t.TempDir()
	cs := connectTestClient(t, dir)

	// Create fixture tree with .gitignore
	files := map[string]string{
		".gitignore":        "ignored_dir/\n*.ign\n",
		".hidden":           "secret match target\n",
		"a.go":              "package main\n// Alpha target\n// beta\n",
		"sub/b.go":          "package sub\n// target line 1\n// middle\n// target line 2\n",
		"sub/skip.tmp":      "target should be skipped by !*.tmp\n",
		"ignored_dir/x.go":  "target inside ignored dir\n",
		"note.ign":          "target in ignored file\n",
		"bin.dat":           "target\x00binary",
		"longline.txt":      strings.Repeat("x", 600) + "target\n",
	}
	for rel, body := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// grep: literal + glob + gitignore + binary skipped
	txt, isErr := callToolText(t, cs, "grep", map[string]any{
		"pattern": "target",
		"glob":    "*.go",
		"literal": true,
	})
	if isErr {
		t.Fatalf("grep failed: %s", txt)
	}
	if !strings.Contains(txt, "a.go:2:") || !strings.Contains(txt, "sub/b.go:2:") {
		t.Fatalf("expected matches in a.go and sub/b.go, got: %q", txt)
	}
	if strings.Contains(txt, "ignored_dir") || strings.Contains(txt, "note.ign") || strings.Contains(txt, "bin.dat") {
		t.Fatalf("grep leaked ignored or binary file: %q", txt)
	}

	// grep: regex + ignoreCase + context + negation glob + long line truncation
	txt, isErr = callToolText(t, cs, "grep", map[string]any{
		"pattern":    "alpha",
		"ignoreCase": true,
		"context":    1,
		"glob":       "!*.tmp",
	})
	if isErr {
		t.Fatalf("grep context failed: %s", txt)
	}
	if !strings.Contains(txt, "a.go-1- package main") || !strings.Contains(txt, "a.go:2: // Alpha target") || !strings.Contains(txt, "a.go-3- // beta") {
		t.Fatalf("expected context lines around match, got: %q", txt)
	}

	txt, isErr = callToolText(t, cs, "grep", map[string]any{
		"pattern": "target",
		"path":    "longline.txt",
	})
	if isErr || !strings.Contains(txt, "... [truncated]") || !strings.Contains(txt, "500 chars") {
		t.Fatalf("expected 500-char line truncation, got isErr=%v text=%q", isErr, txt)
	}

	// find: glob + smart case + gitignore + directory match
	txt, isErr = callToolText(t, cs, "find", map[string]any{
		"pattern": "*.GO",
	})
	if isErr {
		t.Fatalf("find *.GO failed: %s", txt)
	}
	// Uppercase pattern "*.GO" is case-sensitive per fd smart-case, so shouldn't match ".go"
	if txt != "No files found matching pattern" {
		t.Fatalf("expected case-sensitive miss for *.GO, got: %q", txt)
	}

	txt, isErr = callToolText(t, cs, "find", map[string]any{
		"pattern": "*.go",
	})
	if isErr {
		t.Fatalf("find *.go failed: %s", txt)
	}
	if !strings.Contains(txt, "a.go") || !strings.Contains(txt, "sub/b.go") || strings.Contains(txt, "ignored_dir") {
		t.Fatalf("unexpected find *.go output: %q", txt)
	}

	txt, isErr = callToolText(t, cs, "find", map[string]any{
		"pattern": "sub",
	})
	if isErr || !strings.Contains(txt, "sub/") {
		t.Fatalf("expected directory match sub/, got isErr=%v text=%q", isErr, txt)
	}

	// ls: dotfiles, sorting, directory slash, limit
	txt, isErr = callToolText(t, cs, "ls", map[string]any{})
	if isErr {
		t.Fatalf("ls failed: %s", txt)
	}
	if !strings.Contains(txt, ".hidden") || !strings.Contains(txt, "sub/") {
		t.Fatalf("expected dotfiles and dir slash in ls output, got: %q", txt)
	}

	txt, isErr = callToolText(t, cs, "ls", map[string]any{"limit": 2})
	if isErr || !strings.Contains(txt, "2 entries limit reached. Use limit=4 for more") {
		t.Fatalf("expected ls limit notice, got isErr=%v text=%q", isErr, txt)
	}
}

func TestWorkspaceToolStrictAndPersistence(t *testing.T) {
	root := t.TempDir()
	wsFile := filepath.Join(root, "state", "workspaces.json")
	projA := filepath.Join(root, "one", "projA")
	projACollision := filepath.Join(root, "two", "projA")
	projB := filepath.Join(root, "projB")
	for _, d := range []string{projA, projACollision, filepath.Join(projB, "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Strict mode (BaseDir == "") + persistent workspaces.json
	cs := connectTestClientWithOpts(t, server.Options{
		WorkspaceFile: wsFile,
	})

	// 1. Relative / empty paths without workspace must fail in strict mode
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"read", map[string]any{"path": "a.txt"}},
		{"write", map[string]any{"path": "a.txt", "content": "x"}},
		{"ls", map[string]any{}},
		{"find", map[string]any{"pattern": "*.txt"}},
		{"grep", map[string]any{"pattern": "x"}},
		{"bash", map[string]any{"command": "pwd"}},
	} {
		txt, isErr := callToolText(t, cs, tc.tool, tc.args)
		if !isErr || !strings.Contains(txt, "workspace") {
			t.Fatalf("expected strict workspace error for %s(%v), got isErr=%v text=%q", tc.tool, tc.args, isErr, txt)
		}
	}

	// 2. Absolute paths work directly without opening a workspace
	absDirect := filepath.Join(root, "direct.txt")
	if txt, isErr := callToolText(t, cs, "write", map[string]any{"path": absDirect, "content": "direct-ok"}); isErr {
		t.Fatalf("direct abs write failed: %s", txt)
	}
	if txt, isErr := callToolText(t, cs, "read", map[string]any{"path": absDirect}); isErr || txt != "direct-ok" {
		t.Fatalf("direct abs read failed: isErr=%v text=%q", isErr, txt)
	}
	if txt, isErr := callToolText(t, cs, "ls", map[string]any{"path": root}); isErr || !strings.Contains(txt, "direct.txt") {
		t.Fatalf("direct abs ls failed: isErr=%v text=%q", isErr, txt)
	}
	if txt, isErr := callToolText(t, cs, "bash", map[string]any{"command": "pwd", "cwd": projB}); isErr || !strings.Contains(txt, "projB") {
		t.Fatalf("direct abs bash cwd failed: isErr=%v text=%q", isErr, txt)
	}

	// 3. Readable ID derivation (1.A), idempotency, collision suffix, custom ID & conflict rejection
	txt, isErr := callToolText(t, cs, "workspace", map[string]any{"path": projA})
	if isErr || !strings.Contains(txt, `Opened workspace "projA"`) {
		t.Fatalf("expected projA handle, got isErr=%v text=%q", isErr, txt)
	}
	txt, isErr = callToolText(t, cs, "workspace", map[string]any{"path": projA})
	if isErr || !strings.Contains(txt, `Using existing workspace "projA"`) {
		t.Fatalf("expected idempotent projA reuse, got isErr=%v text=%q", isErr, txt)
	}
	txt, isErr = callToolText(t, cs, "workspace", map[string]any{"path": projACollision})
	if isErr || !strings.Contains(txt, `Opened workspace "projA-2"`) {
		t.Fatalf("expected collision disambiguation projA-2, got isErr=%v text=%q", isErr, txt)
	}
	txt, isErr = callToolText(t, cs, "workspace", map[string]any{"path": projB, "id": "b"})
	if isErr || !strings.Contains(txt, `Opened workspace "b"`) {
		t.Fatalf("expected custom ID b, got isErr=%v text=%q", isErr, txt)
	}
	if txt, isErr := callToolText(t, cs, "workspace", map[string]any{"path": projACollision, "id": "b"}); !isErr || !strings.Contains(txt, "already bound") {
		t.Fatalf("expected ID conflict error, got isErr=%v text=%q", isErr, txt)
	}

	// 4. Interleaved isolated operations across workspaces projA and b
	if txt, isErr := callToolText(t, cs, "write", map[string]any{"workspace": "projA", "path": "note.txt", "content": "from-A\n"}); isErr {
		t.Fatalf("write in projA failed: %s", txt)
	}
	if txt, isErr := callToolText(t, cs, "write", map[string]any{"workspace": "b", "path": "sub/note.txt", "content": "from-B\n"}); isErr {
		t.Fatalf("write in b failed: %s", txt)
	}
	if txt, isErr := callToolText(t, cs, "edit", map[string]any{"workspace": "projA", "path": "note.txt", "oldText": "from-A", "newText": "edited-A"}); isErr {
		t.Fatalf("edit in projA failed: %s", txt)
	}
	if txt, isErr := callToolText(t, cs, "read", map[string]any{"workspace": "b", "path": "sub/note.txt"}); isErr || txt != "from-B\n" {
		t.Fatalf("isolation check failed in b: isErr=%v text=%q", isErr, txt)
	}
	if txt, isErr := callToolText(t, cs, "grep", map[string]any{"workspace": "projA", "pattern": "edited-A"}); isErr || !strings.Contains(txt, "note.txt:1: edited-A") {
		t.Fatalf("grep in projA failed: isErr=%v text=%q", isErr, txt)
	}
	if txt, isErr := callToolText(t, cs, "find", map[string]any{"workspace": "b", "pattern": "*.txt"}); isErr || !strings.Contains(txt, "sub/note.txt") {
		t.Fatalf("find in b failed: isErr=%v text=%q", isErr, txt)
	}
	if txt, isErr := callToolText(t, cs, "ls", map[string]any{"workspace": "projA"}); isErr || !strings.Contains(txt, "note.txt") {
		t.Fatalf("ls in projA failed: isErr=%v text=%q", isErr, txt)
	}
	if txt, isErr := callToolText(t, cs, "bash", map[string]any{"workspace": "b", "cwd": "sub", "command": "pwd"}); isErr || !strings.Contains(txt, filepath.Join("projB", "sub")) {
		t.Fatalf("bash workspace+relative cwd failed: isErr=%v text=%q", isErr, txt)
	}

	// Unknown workspace error lists active workspaces
	if txt, isErr := callToolText(t, cs, "read", map[string]any{"workspace": "nope", "path": "note.txt"}); !isErr || !strings.Contains(txt, "projA") {
		t.Fatalf("expected active workspaces hint in error, got isErr=%v text=%q", isErr, txt)
	}

	// 5. Persistence across server restarts (2.B)
	csReloaded := connectTestClientWithOpts(t, server.Options{
		WorkspaceFile: wsFile,
	})
	if txt, isErr := callToolText(t, csReloaded, "workspace", map[string]any{}); isErr || !strings.Contains(txt, "projA ->") || !strings.Contains(txt, "b ->") {
		t.Fatalf("expected persisted workspaces on restart, got isErr=%v text=%q", isErr, txt)
	}
	if txt, isErr := callToolText(t, csReloaded, "read", map[string]any{"workspace": "projA", "path": "note.txt"}); isErr || txt != "edited-A\n" {
		t.Fatalf("expected read via persisted workspace ID, got isErr=%v text=%q", isErr, txt)
	}

	// 6. Close workspace removes it from memory and disk
	if txt, isErr := callToolText(t, csReloaded, "workspace", map[string]any{"action": "close", "id": "projA"}); isErr || !strings.Contains(txt, `Closed workspace "projA"`) {
		t.Fatalf("close workspace failed: isErr=%v text=%q", isErr, txt)
	}
	if _, isErr := callToolText(t, csReloaded, "read", map[string]any{"workspace": "projA", "path": "note.txt"}); !isErr {
		t.Fatalf("expected error reading from closed workspace")
	}
}
