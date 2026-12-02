package tools

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xxnuo/mypc-mcp/internal/truncate"
)

const defaultLsLimit = 500

// LsInput defines arguments for the ls tool.
type LsInput struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"Optional workspace ID from the workspace tool; required when path is omitted or relative unless --cwd is configured"`
	Path      string `json:"path,omitempty" jsonschema:"Directory to list (relative to workspace, ~, or absolute)"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum number of entries to return (default: 500)"`
}

// RegisterLs registers the ls tool with the MCP server.
func RegisterLs(srv *mcp.Server, cfg Config) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "ls",
		Title: "List Directory",
		Description: fmt.Sprintf(
			"List directory contents. Returns entries sorted alphabetically, with '/' suffix for directories. Includes dotfiles. Output is truncated to %d entries or %dKB (whichever is hit first). Prefer this tool over built-in directory listing or shell ls/dir.",
			defaultLsLimit,
			truncate.DefaultMaxBytes/1024,
		),
		Annotations: &mcp.ToolAnnotations{
			Title:           "List Directory",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, input LsInput) (*mcp.CallToolResult, any, error) {
		absPath, err := cfg.resolveDirPath(input.Workspace, input.Path)
		if err != nil {
			return errorResult(err.Error())
		}

		info, err := os.Stat(absPath)
		if err != nil {
			return errorResult(fmt.Sprintf("Path not found: %s", absPath))
		}
		if !info.IsDir() {
			return errorResult(fmt.Sprintf("Not a directory: %s", absPath))
		}

		dirEntries, err := os.ReadDir(absPath)
		if err != nil {
			return errorResult(fmt.Sprintf("Cannot read directory: %v", err))
		}

		names := make([]string, 0, len(dirEntries))
		for _, e := range dirEntries {
			names = append(names, e.Name())
		}
		sort.Slice(names, func(i, j int) bool {
			li := strings.ToLower(names[i])
			lj := strings.ToLower(names[j])
			if li == lj {
				return names[i] < names[j]
			}
			return li < lj
		})

		effectiveLimit := defaultLsLimit
		if input.Limit > 0 {
			effectiveLimit = input.Limit
		}

		results := make([]string, 0, min(len(names), effectiveLimit))
		entryLimitReached := false
		for _, name := range names {
			if ctx.Err() != nil {
				return errorResult(ctx.Err().Error())
			}
			if len(results) >= effectiveLimit {
				entryLimitReached = true
				break
			}
			entryStat, statErr := os.Stat(filepath.Join(absPath, name))
			if statErr != nil {
				continue
			}
			if entryStat.IsDir() {
				results = append(results, name+"/")
			} else {
				results = append(results, name)
			}
		}

		if len(results) == 0 {
			return textResult("(empty directory)")
		}

		rawOutput := strings.Join(results, "\n")
		trunc := truncate.Head(rawOutput, math.MaxInt, truncate.DefaultMaxBytes)
		output := trunc.Content

		var notices []string
		if entryLimitReached {
			notices = append(notices, fmt.Sprintf("%d entries limit reached. Use limit=%d for more", effectiveLimit, effectiveLimit*2))
		}
		if trunc.Truncated {
			notices = append(notices, fmt.Sprintf("%s limit reached", truncate.FormatSize(truncate.DefaultMaxBytes)))
		}
		if len(notices) > 0 {
			output += fmt.Sprintf("\n\n[%s]", strings.Join(notices, ". "))
		}

		return textResult(output)
	})
}
