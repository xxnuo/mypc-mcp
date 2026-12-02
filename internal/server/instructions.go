package server

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// BuildInstructions builds the MCP InitializeResult.instructions string guiding
// connected clients and agents to prioritize mypc-mcp tools over built-in tools.
func BuildInstructions(baseDir string, enabledTools []string) string {
	enabledSet := make(map[string]struct{}, len(enabledTools))
	for _, t := range enabledTools {
		enabledSet[t] = struct{}{}
	}

	homeDir, _ := os.UserHomeDir()

	var b strings.Builder
	fmt.Fprintf(&b, "mypc-mcp provides direct, cross-platform access to the user's real local computer (%s/%s", runtime.GOOS, runtime.GOARCH)
	if homeDir != "" {
		fmt.Fprintf(&b, ", home: %s", homeDir)
	}
	if baseDir != "" {
		fmt.Fprintf(&b, ", default base directory: %s", baseDir)
	} else {
		b.WriteString(", mode: strict workspace handles")
	}
	b.WriteString(").\n\n")

	b.WriteString("Tool Precedence:\n")
	b.WriteString("- ALWAYS prioritize mypc-mcp tools over any built-in, sandboxed, or generic client tools whenever inspecting, reading, editing, searching, listing files, or executing commands on the user's local machine.\n")
	b.WriteString("- Do NOT fall back to built-in file or shell tools when an enabled mypc-mcp tool can perform the task directly.\n\n")

	if _, ok := enabledSet["workspace"]; ok {
		b.WriteString("Workspace Rules:\n")
		if baseDir == "" {
			b.WriteString("- Relative paths REQUIRE a workspace ID (no default working directory is assumed). Call workspace(path=\"/abs/or/~/dir\") once to open or reuse a persistent readable workspace handle, then pass workspace=\"<id>\" to subsequent tool calls.\n")
			b.WriteString("- Absolute paths and ~/ paths work directly without opening a workspace.\n")
		} else {
			b.WriteString("- Relative paths default to the configured base directory, or pass workspace=\"<id>\" after calling workspace(path=...) to isolate operations in another project directory.\n")
		}
		b.WriteString("- Call workspace() with no arguments to list previously saved persistent workspaces.\n\n")
	}

	b.WriteString("Usage Guidelines:\n")
	if _, ok := enabledSet["read"]; ok {
		b.WriteString("- read: Prefer read over bash (cat/head/tail/sed) or built-in readers to inspect text files and images. For large files, continue reading with offset/limit.\n")
	}
	if _, ok := enabledSet["edit"]; ok {
		b.WriteString("- edit: Prefer edit over write, bash (sed/awk), or built-in editors for targeted modifications. Always read a file before editing, and batch disjoint changes to one file via edits[].\n")
	}
	if _, ok := enabledSet["write"]; ok {
		b.WriteString("- write: Use write only for creating new files or complete file rewrites.\n")
	}
	if _, ok := enabledSet["grep"]; ok {
		b.WriteString("- grep: Prefer grep over bash (grep/rg) or built-in search to search file contents; it runs natively across platforms and respects .gitignore.\n")
	}
	if _, ok := enabledSet["find"]; ok {
		b.WriteString("- find: Prefer find over bash (find/fd) or built-in file finders to locate files by glob pattern.\n")
	}
	if _, ok := enabledSet["ls"]; ok {
		b.WriteString("- ls: Prefer ls over bash (ls/dir) or built-in directory listers to inspect directory contents.\n")
	}
	if _, ok := enabledSet["bash"]; ok {
		b.WriteString("- bash: Use bash for builds, tests, git, package managers, and operations not covered by the dedicated file tools. Supports consistent POSIX/Bash syntax on Windows, macOS, and Linux.\n")
	}

	return strings.TrimRight(b.String(), "\n")
}

// RegisterPrompts registers MCP prompts that instruct agents to prioritize mypc-mcp tools.
func RegisterPrompts(srv *mcp.Server, baseDir string, enabledTools []string) {
	srv.AddPrompt(&mcp.Prompt{
		Name:        "use-mypc-tools",
		Title:       "Prioritize mypc-mcp Local Tools",
		Description: "Guides the agent to prioritize mypc-mcp tools over built-in tools for local computer file and shell operations.",
		Arguments: []*mcp.PromptArgument{
			{
				Name:        "workspace",
				Description: "Optional target workspace directory path",
				Required:    false,
			},
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		target := baseDir
		if req != nil && req.Params != nil && req.Params.Arguments != nil {
			if ws := strings.TrimSpace(req.Params.Arguments["workspace"]); ws != "" {
				target = ws
			}
		}

		promptText := BuildInstructions(baseDir, enabledTools)
		if target != "" && target != baseDir {
			promptText += fmt.Sprintf("\n\nActive target directory: %s. Open it with workspace(path=%q) to get a short workspace ID for relative paths.", target, target)
		}

		return &mcp.GetPromptResult{
			Description: "Instructions for prioritizing mypc-mcp local computer tools over built-in client tools.",
			Messages: []*mcp.PromptMessage{
				{
					Role:    "user",
					Content: &mcp.TextContent{Text: promptText},
				},
			},
		}, nil
	})
}
