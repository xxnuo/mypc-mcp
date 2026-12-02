package tools

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xxnuo/mypc-mcp/internal/filelock"
)

// EditInput defines arguments for the edit tool, supporting both Pi's edits[]
// array and single-edit oldText/newText fields.
type EditInput struct {
	Workspace string     `json:"workspace,omitempty" jsonschema:"Optional workspace ID from the workspace tool; required for relative paths unless --cwd is configured"`
	Path      string     `json:"path" jsonschema:"Path to the file to edit (relative to workspace, ~, or absolute)"`
	Edits     []EditItem `json:"edits,omitempty" jsonschema:"One or more targeted replacements. Each edit is matched against the original file, not incrementally. Do not include overlapping or nested edits."`
	OldText   string     `json:"oldText,omitempty" jsonschema:"Exact text for a single targeted replacement (optional alternative to edits)"`
	NewText   string     `json:"newText,omitempty" jsonschema:"Replacement text for oldText (optional alternative to edits)"`
}

// RegisterEdit registers the edit tool with the MCP server.
func RegisterEdit(srv *mcp.Server, cfg Config) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "edit",
		Title:       "Edit File",
		Description: "Edit a single file using exact text replacement. Every edits[].oldText must match a unique, non-overlapping region of the original file. If two changes affect the same block or nearby lines, merge them into one edit instead of emitting overlapping edits. Do not include large unchanged regions just to connect distant changes. Prefer this tool over built-in editors, write, or shell sed/awk for targeted local file edits.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Edit File",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  false,
			OpenWorldHint:   boolPtr(false),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, input EditInput) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(input.Path) == "" {
			return errorResult("path is required")
		}

		edits := make([]EditItem, 0, len(input.Edits)+1)
		edits = append(edits, input.Edits...)
		if input.OldText != "" || input.NewText != "" {
			edits = append(edits, EditItem{
				OldText: input.OldText,
				NewText: input.NewText,
			})
		}
		if len(edits) == 0 {
			return errorResult("Edit tool input is invalid. edits must contain at least one replacement.")
		}

		absPath, err := cfg.resolveFilePath(input.Workspace, input.Path, false)
		if err != nil {
			return errorResult(err.Error())
		}

		var diffOut string
		err = filelock.WithLock(absPath, func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			info, statErr := os.Stat(absPath)
			if statErr != nil {
				return fmt.Errorf("could not edit file: %s. %w", input.Path, statErr)
			}
			if info.IsDir() {
				return fmt.Errorf("cannot edit directory: %s", input.Path)
			}

			rawBytes, readErr := os.ReadFile(absPath)
			if readErr != nil {
				return fmt.Errorf("could not edit file: %s. %w", input.Path, readErr)
			}

			bom, content := splitBOM(string(rawBytes))
			normalizedContent := normalizeToLF(content)

			baseContent, newContent, replacements, applyErr := applyEditsToNormalizedContent(normalizedContent, edits, input.Path)
			if applyErr != nil {
				return applyErr
			}

			diffOut = generateEditDiff(input.Path, baseContent, newContent)

			var finalBody string
			if content == normalizedContent {
				finalBody = newContent
			} else {
				finalBody = applyReplacementsToOriginal(content, replacements)
			}

			finalContent := bom + finalBody
			return writeFileAtomic(absPath, []byte(finalContent), info.Mode().Perm())
		})
		if err != nil {
			return errorResult(err.Error())
		}

		msg := fmt.Sprintf("Successfully replaced %d block(s) in %s.", len(edits), input.Path)
		if diffOut != "" {
			msg += "\n\n" + diffOut
		}
		return textResult(msg)
	})
}
