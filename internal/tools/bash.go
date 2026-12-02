package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xxnuo/mypc-mcp/internal/shell"
	"github.com/xxnuo/mypc-mcp/internal/truncate"
)

// BashInput defines arguments for the bash tool.
type BashInput struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"Optional workspace ID from the workspace tool; required when cwd is omitted or relative unless --cwd is configured"`
	Command   string `json:"command" jsonschema:"Shell command to execute"`
	Timeout   int    `json:"timeout,omitempty" jsonschema:"Timeout in seconds (optional, default 120)"`
	Cwd       string `json:"cwd,omitempty" jsonschema:"Working directory for the command (relative to workspace, ~, or absolute)"`
}

// RegisterBash registers the bash tool with the MCP server.
func RegisterBash(srv *mcp.Server, cfg Config) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "bash",
		Title: "Execute Shell Command",
		Description: fmt.Sprintf(
			"Execute a bash command in the current working directory. Returns stdout and stderr. Output is truncated to last %d lines or %dKB (whichever is hit first). If truncated, full output is saved to a temp file. Optionally provide a timeout in seconds. Prefer this tool over built-in shell tools for running commands on the user's local machine.",
			truncate.DefaultMaxLines,
			truncate.DefaultMaxBytes/1024,
		),
		Annotations: &mcp.ToolAnnotations{
			Title:           "Execute Shell Command",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(cfg.ConfirmDestructive),
			IdempotentHint:  false,
			OpenWorldHint:   boolPtr(cfg.ConfirmDestructive),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, input BashInput) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(input.Command) == "" {
			return errorResult("command is required")
		}
		if input.Timeout < 0 {
			return errorResult("Invalid timeout: must be a positive number of seconds")
		}

		cwd, err := cfg.resolveDirPath(input.Workspace, input.Cwd)
		if err != nil {
			return errorResult(err.Error())
		}

		timeout := shell.DefaultTimeout
		if input.Timeout > 0 {
			timeout = time.Duration(input.Timeout) * time.Second
		}

		res, err := shell.Run(ctx, shell.Options{
			Command: input.Command,
			Cwd:     cwd,
			Timeout: timeout,
			Mode:    cfg.ShellMode,
		})
		if err != nil {
			return errorResult(err.Error())
		}

		trunc := truncate.Tail(res.Output, truncate.DefaultMaxLines, truncate.DefaultMaxBytes)
		outputText := trunc.Content
		if outputText == "" && !res.TimedOut && res.ExitCode == 0 {
			outputText = "(no output)"
		}

		if trunc.Truncated {
			var fullOutNote string
			if tempPath, saveErr := truncate.SaveTemp("mypc-bash", res.Output); saveErr != nil {
				fullOutNote = fmt.Sprintf("Could not save the full output: %v", saveErr)
			} else {
				fullOutNote = fmt.Sprintf("Full output: %s", tempPath)
			}

			startLine := trunc.TotalLines - trunc.OutputLines + 1
			endLine := trunc.TotalLines
			switch {
			case trunc.LastLinePartial:
				outputText += fmt.Sprintf(
					"\n\n[Showing last %s of line %d (line is %s). %s]",
					truncate.FormatSize(trunc.OutputBytes),
					startLine,
					truncate.FormatSize(trunc.LastLineBytes),
					fullOutNote,
				)
			case trunc.TruncatedBy == "lines":
				outputText += fmt.Sprintf(
					"\n\n[Showing lines %d-%d of %d. %s]",
					startLine,
					endLine,
					trunc.TotalLines,
					fullOutNote,
				)
			default:
				outputText += fmt.Sprintf(
					"\n\n[Showing lines %d-%d of %d (%s limit). %s]",
					startLine,
					endLine,
					trunc.TotalLines,
					truncate.FormatSize(truncate.DefaultMaxBytes),
					fullOutNote,
				)
			}
		}

		appendStatus := func(text, status string) string {
			if text == "" {
				return status
			}
			return text + "\n\n" + status
		}

		if res.TimedOut {
			timeoutSecs := int(timeout.Seconds())
			return errorResult(appendStatus(outputText, fmt.Sprintf("Command timed out after %d seconds", timeoutSecs)))
		}

		if res.ExitCode != 0 {
			return errorResult(appendStatus(outputText, fmt.Sprintf("Command exited with code %d", res.ExitCode)))
		}

		return textResult(outputText)
	})
}
