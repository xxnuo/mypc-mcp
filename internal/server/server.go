package server

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xxnuo/mypc-mcp/internal/tools"
	"github.com/xxnuo/mypc-mcp/internal/workspace"
)

// AllTools defines the default Pi-aligned toolset + workspace handle manager (all 8 enabled by default).
var AllTools = []string{"workspace", "read", "write", "edit", "bash", "grep", "find", "ls"}

// Options configures the MCP server.
type Options struct {
	Version                     string
	BaseDir                     string
	ShellMode                   string
	EnabledTools                []string
	WorkspaceFile               string
	DisableWorkspacePersistence bool
	ConfirmDestructive          bool
}

// ParseToolsFlag splits and validates a comma-separated list of tool names.
func ParseToolsFlag(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return append([]string(nil), AllTools...), nil
	}
	valid := make(map[string]struct{}, len(AllTools))
	for _, name := range AllTools {
		valid[name] = struct{}{}
	}

	parts := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		name := strings.ToLower(strings.TrimSpace(p))
		if name == "" {
			continue
		}
		if _, ok := valid[name]; !ok {
			return nil, fmt.Errorf("unknown tool %q (valid: %s)", name, strings.Join(AllTools, ", "))
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("at least one tool must be enabled")
	}
	return out, nil
}

// New creates an MCP server with the configured tools registered.
func New(opts Options) (*mcp.Server, error) {
	var absBase string
	if strings.TrimSpace(opts.BaseDir) != "" {
		var err error
		absBase, err = filepath.Abs(opts.BaseDir)
		if err != nil {
			return nil, err
		}
	}

	wsStore, err := workspace.New(workspace.Options{
		DefaultDir:         absBase,
		FilePath:           opts.WorkspaceFile,
		DisablePersistence: opts.DisableWorkspacePersistence,
	})
	if err != nil {
		return nil, err
	}

	shellMode := opts.ShellMode
	if strings.TrimSpace(shellMode) == "" {
		shellMode = "builtin"
	}

	enabled := opts.EnabledTools
	if len(enabled) == 0 {
		enabled = AllTools
	}

	ver := opts.Version
	if ver == "" {
		ver = "0.1.3"
	}

	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "mypc-mcp",
		Version: ver,
	}, &mcp.ServerOptions{
		Instructions: BuildInstructions(absBase, enabled),
	})

	RegisterPrompts(srv, absBase, enabled)

	cfg := tools.Config{
		BaseDir:            absBase,
		ShellMode:          shellMode,
		Workspaces:         wsStore,
		ConfirmDestructive: opts.ConfirmDestructive,
	}

	for _, name := range enabled {
		switch name {
		case "workspace":
			tools.RegisterWorkspace(srv, cfg)
		case "read":
			tools.RegisterRead(srv, cfg)
		case "write":
			tools.RegisterWrite(srv, cfg)
		case "edit":
			tools.RegisterEdit(srv, cfg)
		case "bash":
			tools.RegisterBash(srv, cfg)
		case "grep":
			tools.RegisterGrep(srv, cfg)
		case "find":
			tools.RegisterFind(srv, cfg)
		case "ls":
			tools.RegisterLs(srv, cfg)
		default:
			return nil, fmt.Errorf("unknown tool %q", name)
		}
	}

	return srv, nil
}
