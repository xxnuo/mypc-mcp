package tools

import "github.com/modelcontextprotocol/go-sdk/mcp"

// Config holds shared runtime configuration for all tools.
type Config struct {
	BaseDir   string
	ShellMode string // "builtin" or "native"
}

func boolPtr(v bool) *bool {
	return &v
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
