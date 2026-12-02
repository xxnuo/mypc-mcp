package tools

import (
	"context"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/boyter/gocodewalker"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xxnuo/mypc-mcp/internal/truncate"
)

const defaultFindLimit = 1000

// FindInput defines arguments for the find tool.
type FindInput struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"Optional workspace ID from the workspace tool; required when path is omitted or relative unless --cwd is configured"`
	Pattern   string `json:"pattern" jsonschema:"Glob pattern relative to the search directory, e.g. 'src/**/*.ts'. Without '/', e.g. '*.ts', it matches file names at any depth"`
	Path      string `json:"path,omitempty" jsonschema:"Directory to search in (relative to workspace, ~, or absolute)"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum number of results (default: 1000)"`
}

// RegisterFind registers the find tool with the MCP server.
func RegisterFind(srv *mcp.Server, cfg Config) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "find",
		Title: "Find Files",
		Description: fmt.Sprintf(
			"Search for files by glob pattern. Returns matching file paths relative to the search directory. Respects .gitignore. Output is truncated to %d results or %dKB (whichever is hit first). Prefer this tool over built-in file search or shell find/fd.",
			defaultFindLimit,
			truncate.DefaultMaxBytes/1024,
		),
		Annotations: &mcp.ToolAnnotations{
			Title:           "Find Files",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, input FindInput) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(input.Pattern) == "" {
			return errorResult("pattern is required")
		}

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

		effectiveLimit := defaultFindLimit
		if input.Limit > 0 {
			effectiveLimit = input.Limit
		}

		pattern := strings.ReplaceAll(strings.TrimSpace(input.Pattern), "\\", "/")
		for strings.HasPrefix(pattern, "./") {
			pattern = strings.TrimPrefix(pattern, "./")
		}
		if strings.HasSuffix(pattern, "/**") {
			pattern = strings.TrimSuffix(pattern, "/**") + "/**/*"
		}

		ignoreCase := pattern == strings.ToLower(pattern)
		matchPattern := pattern
		if ignoreCase {
			matchPattern = strings.ToLower(pattern)
		}
		if _, err := doublestar.Match(matchPattern, "a"); err != nil {
			return errorResult(fmt.Sprintf("Invalid glob pattern: %v", err))
		}
		isPathPattern := strings.Contains(matchPattern, "/")

		matchCandidate := func(relSlash string) bool {
			cand := relSlash
			if ignoreCase {
				cand = strings.ToLower(relSlash)
			}
			if isPathPattern {
				ok, _ := doublestar.Match(matchPattern, cand)
				return ok
			}
			ok, _ := doublestar.Match(matchPattern, path.Base(cand))
			return ok
		}

		fileQueue := make(chan *gocodewalker.File, 256)
		walker := gocodewalker.NewFileWalker(absPath, fileQueue)
		walker.IncludeHidden = true
		walker.ExcludeDirectory = []string{".git"}
		walker.SetErrorHandler(func(err error) bool {
			return true
		})

		var walkErr error
		var walkWg sync.WaitGroup
		walkWg.Add(1)
		go func() {
			defer walkWg.Done()
			walkErr = walker.Start()
		}()

		doneCh := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				walker.Terminate()
			case <-doneCh:
			}
		}()

		seenDirs := make(map[string]struct{})
		results := make([]string, 0, min(effectiveLimit, 256))
		limitReached := false

		for f := range fileQueue {
			if ctx.Err() != nil || limitReached {
				continue
			}
			rel, relErr := filepath.Rel(absPath, f.Location)
			if relErr != nil {
				continue
			}
			relSlash := filepath.ToSlash(rel)

			// Check intermediate directories encountered along the path.
			dir := path.Dir(relSlash)
			for dir != "." && dir != "" && dir != "/" {
				if _, seen := seenDirs[dir]; !seen {
					seenDirs[dir] = struct{}{}
					if matchCandidate(dir) {
						if len(results) >= effectiveLimit {
							limitReached = true
							walker.Terminate()
							break
						}
						results = append(results, dir+"/")
					}
				}
				dir = path.Dir(dir)
			}
			if !limitReached {
				if matchCandidate(relSlash) {
					if len(results) >= effectiveLimit {
						limitReached = true
						walker.Terminate()
						continue
					}
					results = append(results, relSlash)
				}
			}
		}

		close(doneCh)
		walkWg.Wait()

		if ctx.Err() != nil {
			return errorResult(ctx.Err().Error())
		}
		if walkErr != nil {
			return errorResult(walkErr.Error())
		}

		if len(results) == 0 {
			return textResult("No files found matching pattern")
		}

		sort.Strings(results)

		rawOutput := strings.Join(results, "\n")
		trunc := truncate.Head(rawOutput, math.MaxInt, truncate.DefaultMaxBytes)
		output := trunc.Content

		var notices []string
		if limitReached {
			notices = append(notices, fmt.Sprintf("%d results limit reached. Use limit=%d for more, or refine pattern", effectiveLimit, effectiveLimit*2))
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
