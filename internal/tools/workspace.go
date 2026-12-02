package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// WorkspaceInput defines arguments for the workspace management tool.
type WorkspaceInput struct {
	Action string `json:"action,omitempty" jsonschema:"Action to perform: 'open' (default when path is provided), 'list' (default when no args), or 'close'"`
	Path   string `json:"path,omitempty" jsonschema:"Directory path to open as a workspace (absolute, ~, or relative to default base directory if configured)"`
	ID     string `json:"id,omitempty" jsonschema:"Optional short workspace ID alias (auto-derived from directory name if omitted; required for action='close')"`
}

// RegisterWorkspace registers the workspace management tool with the MCP server.
func RegisterWorkspace(srv *mcp.Server, cfg Config) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "workspace",
		Title:       "Manage Workspaces",
		Description: "Open, list, or close persistent isolated workspace handles mapped to local directories. Call workspace(path=...) once to get a short readable workspace ID, then pass workspace='<id>' to read, write, edit, bash, grep, find, or ls so relative paths stay isolated per conversation.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Manage Workspaces",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, input WorkspaceInput) (*mcp.CallToolResult, any, error) {
		if cfg.Workspaces == nil {
			return errorResult("workspace store is not configured")
		}

		action := strings.ToLower(strings.TrimSpace(input.Action))
		if action == "" {
			if strings.TrimSpace(input.Path) != "" {
				action = "open"
			} else {
				action = "list"
			}
		}

		switch action {
		case "open":
			id, absDir, created, err := cfg.Workspaces.Open(input.Path, input.ID)
			if err != nil {
				return errorResult(err.Error())
			}
			verb := "Using existing"
			if created {
				verb = "Opened"
			}
			return textResult(fmt.Sprintf(
				"%s workspace %q -> %s\nPass workspace=%q to read, write, edit, bash, grep, find, or ls to use relative paths in this directory.",
				verb, id, absDir, id,
			))

		case "list":
			entries := cfg.Workspaces.List()
			var b strings.Builder
			if def := cfg.Workspaces.DefaultDir(); def != "" {
				fmt.Fprintf(&b, "Default base directory: %s\n", def)
			} else {
				b.WriteString("Mode: strict (relative paths require a workspace ID; absolute and ~/ paths work directly)\n")
			}
			if len(entries) == 0 {
				b.WriteString("(no open workspaces)")
			} else {
				b.WriteString("Workspaces:\n")
				for _, e := range entries {
					fmt.Fprintf(&b, "- %s -> %s\n", e.ID, e.Path)
				}
			}
			return textResult(strings.TrimRight(b.String(), "\n"))

		case "close":
			id := strings.TrimSpace(input.ID)
			if id == "" {
				return errorResult("id is required for action='close'")
			}
			removed, err := cfg.Workspaces.Close(id)
			if err != nil {
				return errorResult(err.Error())
			}
			if !removed {
				return errorResult(fmt.Sprintf("workspace %q not found", id))
			}
			return textResult(fmt.Sprintf("Closed workspace %q", id))

		default:
			return errorResult(fmt.Sprintf("unknown workspace action %q (expected open, list, or close)", action))
		}
	})
}
