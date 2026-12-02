package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xxnuo/mypc-mcp/internal/filelock"
)

// WriteInput defines arguments for the write tool.
type WriteInput struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"Optional workspace ID from the workspace tool; required for relative paths unless --cwd is configured"`
	Path      string `json:"path" jsonschema:"Path to the file to write (relative to workspace, ~, or absolute)"`
	Content   string `json:"content" jsonschema:"Content to write to the file"`
}

// RegisterWrite registers the write tool with the MCP server.
func RegisterWrite(srv *mcp.Server, cfg Config) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "write",
		Title:       "Write File",
		Description: "Write content to a file. Creates the file if it doesn't exist, overwrites if it does. Automatically creates parent directories. Prefer this tool over built-in writers for creating or rewriting local files.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Write File",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(cfg.ConfirmDestructive),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, input WriteInput) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(input.Path) == "" {
			return errorResult("path is required")
		}

		absPath, err := cfg.resolveFilePath(input.Workspace, input.Path, false)
		if err != nil {
			return errorResult(err.Error())
		}

		err = filelock.WithLock(absPath, func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			dir := filepath.Dir(absPath)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if info, statErr := os.Stat(absPath); statErr == nil {
				if info.IsDir() {
					return fmt.Errorf("cannot overwrite directory: %s", input.Path)
				}
				mode = info.Mode().Perm()
			}
			return writeFileAtomic(absPath, []byte(input.Content), mode)
		})
		if err != nil {
			return errorResult(err.Error())
		}

		return textResult(fmt.Sprintf("Successfully wrote %d bytes to %s", len(input.Content), input.Path))
	})
}

func writeFileAtomic(absPath string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(absPath)
	tmp, err := os.CreateTemp(dir, ".mypc-write-*")
	if err != nil {
		return os.WriteFile(absPath, data, mode)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, absPath); err != nil {
		// Fallback for Windows when target exists or is temporarily locked.
		return os.WriteFile(absPath, data, mode)
	}
	cleanup = false
	return nil
}
