package tools

import (
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xxnuo/mypc-mcp/internal/pathutil"
	"github.com/xxnuo/mypc-mcp/internal/workspace"
)

// Config holds shared runtime configuration for all tools.
type Config struct {
	BaseDir            string
	ShellMode          string // "builtin" or "native"
	Workspaces         *workspace.Store
	ConfirmDestructive bool
}

func boolPtr(v bool) *bool {
	return &v
}

func (c Config) resolveFilePath(workspaceID, inputPath string, forRead bool) (string, error) {
	if c.Workspaces != nil {
		return c.Workspaces.ResolvePath(workspaceID, inputPath, forRead)
	}
	if strings.TrimSpace(workspaceID) != "" {
		return "", fmt.Errorf("workspace store is not configured")
	}
	if forRead {
		return pathutil.ResolveRead(c.BaseDir, inputPath)
	}
	return pathutil.Resolve(c.BaseDir, inputPath)
}

func (c Config) resolveDirPath(workspaceID, inputPath string) (string, error) {
	if c.Workspaces != nil {
		return c.Workspaces.ResolveDir(workspaceID, inputPath)
	}
	if strings.TrimSpace(workspaceID) != "" {
		return "", fmt.Errorf("workspace store is not configured")
	}
	return pathutil.Resolve(c.BaseDir, inputPath)
}

func textResult(text string) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: text},
		},
	}, nil, nil
}

func errorResult(msg string) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{
			&mcp.TextContent{Text: msg},
		},
	}, nil, nil
}
