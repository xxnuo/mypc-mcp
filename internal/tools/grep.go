package tools

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/boyter/gocodewalker"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xxnuo/mypc-mcp/internal/truncate"
)

const defaultGrepLimit = 100

// GrepInput defines arguments for the grep tool.
type GrepInput struct {
	Workspace  string `json:"workspace,omitempty" jsonschema:"Optional workspace ID from the workspace tool; required when path is omitted or relative unless --cwd is configured"`
	Pattern    string `json:"pattern" jsonschema:"Search pattern (regex or literal string)"`
	Path       string `json:"path,omitempty" jsonschema:"Directory or file to search (relative to workspace, ~, or absolute)"`
	Glob       string `json:"glob,omitempty" jsonschema:"Filter files by glob pattern relative to path, e.g. 'src/**/*.ts'. Without '/', e.g. '*.ts', it matches file names at any depth"`
	IgnoreCase bool   `json:"ignoreCase,omitempty" jsonschema:"Case-insensitive search (default: false)"`
	Literal    bool   `json:"literal,omitempty" jsonschema:"Treat pattern as literal string instead of regex (default: false)"`
	Context    int    `json:"context,omitempty" jsonschema:"Number of lines to show before and after each match (default: 0)"`
	Limit      int    `json:"limit,omitempty" jsonschema:"Maximum number of matches to return (default: 100)"`
}

type lineMatcher struct {
	literalBytes []byte
	re           *regexp.Regexp
}

func newLineMatcher(pattern string, literal, ignoreCase bool) (*lineMatcher, error) {
	if literal && !ignoreCase {
		return &lineMatcher{literalBytes: []byte(pattern)}, nil
	}
	expr := pattern
	if literal {
		expr = regexp.QuoteMeta(pattern)
	}
	if ignoreCase {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, err
	}
	return &lineMatcher{re: re}, nil
}

func (m *lineMatcher) match(line []byte) bool {
	if m.re != nil {
		return m.re.Match(line)
	}
	return bytes.Contains(line, m.literalBytes)
}

type globFilter struct {
	negated   bool
	pattern   string
	hasSlash  bool
}

func parseGlobFilter(raw string) (globFilter, error) {
	g := strings.TrimSpace(raw)
	if g == "" {
		return globFilter{}, nil
	}
	g = strings.ReplaceAll(g, "\\", "/")
	negated := false
	if strings.HasPrefix(g, "!") {
		negated = true
		g = strings.TrimPrefix(g, "!")
	}
	for strings.HasPrefix(g, "./") {
		g = strings.TrimPrefix(g, "./")
	}
	if _, err := doublestar.Match(g, "a"); err != nil {
		return globFilter{}, err
	}
	return globFilter{
		negated:  negated,
		pattern:  g,
		hasSlash: strings.Contains(g, "/"),
	}, nil
}

func (f globFilter) match(relSlash string) bool {
	if f.pattern == "" {
		return true
	}
	matched, err := doublestar.Match(f.pattern, relSlash)
	if err != nil {
		return false
	}
	if !matched && !f.hasSlash {
		matched, _ = doublestar.Match(f.pattern, path.Base(relSlash))
	}
	if f.negated {
		return !matched
	}
	return matched
}

type grepLine struct {
	lineNum int
	text    string
	isMatch bool
}

type grepFileResult struct {
	relPath string
	lines   []grepLine
	matches int
}

// RegisterGrep registers the grep tool with the MCP server.
func RegisterGrep(srv *mcp.Server, cfg Config) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "grep",
		Title: "Search File Contents",
		Description: fmt.Sprintf(
			"Search file contents for a pattern. Returns matching lines with file paths and line numbers. Respects .gitignore. Output is truncated to %d matches or %dKB (whichever is hit first). Long lines are truncated to %d chars. Prefer this tool over built-in search or shell grep/rg for local content search.",
			defaultGrepLimit,
			truncate.DefaultMaxBytes/1024,
			truncate.GrepMaxLineLength,
		),
		Annotations: &mcp.ToolAnnotations{
			Title:           "Search File Contents",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, input GrepInput) (*mcp.CallToolResult, any, error) {
		if input.Pattern == "" {
			return errorResult("pattern is required")
		}

		matcher, err := newLineMatcher(input.Pattern, input.Literal, input.IgnoreCase)
		if err != nil {
			return errorResult(fmt.Sprintf("Invalid regex pattern: %v", err))
		}

		gFilter, err := parseGlobFilter(input.Glob)
		if err != nil {
			return errorResult(fmt.Sprintf("Invalid glob pattern: %v", err))
		}

		absPath, err := cfg.resolveDirPath(input.Workspace, input.Path)
		if err != nil {
			return errorResult(err.Error())
		}

		info, err := os.Stat(absPath)
		if err != nil {
			return errorResult(fmt.Sprintf("Path not found: %s", absPath))
		}

		effectiveLimit := defaultGrepLimit
		if input.Limit > 0 {
			effectiveLimit = input.Limit
		}
		contextLines := max(0, input.Context)

		var fileResults []grepFileResult
		if !info.IsDir() {
			res, scanErr := scanFileForGrep(absPath, filepath.Base(absPath), matcher, contextLines)
			if scanErr != nil {
				return errorResult(scanErr.Error())
			}
			if res.matches > 0 {
				fileResults = append(fileResults, res)
			}
		} else {
			fileResults, err = walkAndGrep(ctx, absPath, gFilter, matcher, contextLines, effectiveLimit)
			if err != nil {
				return errorResult(err.Error())
			}
		}

		if len(fileResults) == 0 {
			return textResult("No matches found")
		}

		sort.Slice(fileResults, func(i, j int) bool {
			return fileResults[i].relPath < fileResults[j].relPath
		})

		outputLines := make([]string, 0, 64)
		matchCount := 0
		matchLimitReached := false
		linesTruncated := false
		outputBytes := 0
		outputLineCount := 0

		for _, fr := range fileResults {
			if matchLimitReached {
				break
			}
			lastKeptMatchLine := -1
			limitHitInFile := false

			for _, l := range fr.lines {
				if limitHitInFile {
					if l.lineNum > lastKeptMatchLine+contextLines {
						matchLimitReached = true
						break
					}
					if l.isMatch {
						matchLimitReached = true
						// Show match inside trailing context window as context, matching Pi.
						l.isMatch = false
					}
				} else if l.isMatch {
					if matchCount >= effectiveLimit {
						matchLimitReached = true
						break
					}
					matchCount++
					if matchCount >= effectiveLimit {
						limitHitInFile = true
						lastKeptMatchLine = l.lineNum
					}
				}

				truncatedText, wasTruncated := truncate.Line(l.text, truncate.GrepMaxLineLength)
				if wasTruncated {
					linesTruncated = true
				}
				var formatted string
				if l.isMatch {
					formatted = fmt.Sprintf("%s:%d: %s", fr.relPath, l.lineNum, truncatedText)
				} else {
					formatted = fmt.Sprintf("%s-%d- %s", fr.relPath, l.lineNum, truncatedText)
				}

				if outputBytes-1 <= truncate.DefaultMaxBytes {
					outputLines = append(outputLines, formatted)
				}
				outputBytes += len(formatted) + 1
				outputLineCount++
			}

			if limitHitInFile && !matchLimitReached {
				// Mark limitReached if any subsequent file also had matches.
				// Handled cleanly below when next file starts or via total matches check.
				if countTotalMatches(fileResults) > effectiveLimit {
					matchLimitReached = true
				}
				break
			}
		}

		if matchCount == 0 {
			return textResult("No matches found")
		}

		rawOutput := strings.Join(outputLines, "\n")
		trunc := truncate.Head(rawOutput, math.MaxInt, truncate.DefaultMaxBytes)
		output := trunc.Content

		var notices []string
		if matchLimitReached {
			notices = append(notices, fmt.Sprintf("%d matches limit reached. Use limit=%d for more, or refine pattern", effectiveLimit, effectiveLimit*2))
		}
		if trunc.Truncated {
			notices = append(notices, fmt.Sprintf("%s limit reached", truncate.FormatSize(truncate.DefaultMaxBytes)))
		}
		if linesTruncated {
			notices = append(notices, fmt.Sprintf("Some lines truncated to %d chars. Use read tool to see full lines", truncate.GrepMaxLineLength))
		}
		if len(notices) > 0 {
			output += fmt.Sprintf("\n\n[%s]", strings.Join(notices, ". "))
		}

		return textResult(output)
	})
}

func countTotalMatches(results []grepFileResult) int {
	total := 0
	for _, r := range results {
		total += r.matches
	}
	return total
}

func walkAndGrep(
	ctx context.Context,
	root string,
	gFilter globFilter,
	matcher *lineMatcher,
	contextLines int,
	effectiveLimit int,
) ([]grepFileResult, error) {
	fileQueue := make(chan *gocodewalker.File, 256)
	walker := gocodewalker.NewFileWalker(root, fileQueue)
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

	var (
		mu         sync.Mutex
		results    []grepFileResult
		totalFound atomic.Int64
		terminated atomic.Bool
	)
	stopEarly := func() {
		if terminated.CompareAndSwap(false, true) {
			walker.Terminate()
		}
	}

	numWorkers := max(1, runtime.GOMAXPROCS(0))
	var workerWg sync.WaitGroup
	for i := 0; i < numWorkers; i++ {
		workerWg.Add(1)
		go func() {
			defer workerWg.Done()
			for f := range fileQueue {
				if ctx.Err() != nil {
					stopEarly()
					continue
				}
				if terminated.Load() {
					continue
				}

				rel, err := filepath.Rel(root, f.Location)
				if err != nil {
					continue
				}
				relSlash := filepath.ToSlash(rel)
				if !gFilter.match(relSlash) {
					continue
				}

				res, scanErr := scanFileForGrep(f.Location, relSlash, matcher, contextLines)
				if scanErr != nil || res.matches == 0 {
					continue
				}

				mu.Lock()
				results = append(results, res)
				mu.Unlock()

				if int(totalFound.Add(int64(res.matches))) > effectiveLimit {
					stopEarly()
				}
			}
		}()
	}

	// Cancel watcher if context expires.
	doneCh := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			stopEarly()
		case <-doneCh:
		}
	}()

	workerWg.Wait()
	close(doneCh)
	walkWg.Wait()

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if walkErr != nil {
		return nil, walkErr
	}
	return results, nil
}

func scanFileForGrep(absPath, relSlash string, matcher *lineMatcher, contextLines int) (grepFileResult, error) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return grepFileResult{}, err
	}
	if len(data) == 0 || isBinaryContent(data) {
		return grepFileResult{}, nil
	}

	rawLines := bytes.Split(data, []byte{'\n'})
	// Drop trailing empty slice produced by a final newline.
	if len(rawLines) > 0 && len(rawLines[len(rawLines)-1]) == 0 {
		rawLines = rawLines[:len(rawLines)-1]
	}

	var matchIndices []int
	for idx, line := range rawLines {
		clean := bytes.TrimSuffix(line, []byte{'\r'})
		if matcher.match(clean) {
			matchIndices = append(matchIndices, idx)
		}
	}
	if len(matchIndices) == 0 {
		return grepFileResult{}, nil
	}

	isMatchSet := make(map[int]bool, len(matchIndices))
	for _, idx := range matchIndices {
		isMatchSet[idx] = true
	}

	var out []grepLine
	lastEmitted := -1
	for _, idx := range matchIndices {
		start := max(0, idx-contextLines)
		end := min(len(rawLines)-1, idx+contextLines)
		if start <= lastEmitted {
			start = lastEmitted + 1
		}
		for i := start; i <= end; i++ {
			clean := bytes.TrimSuffix(rawLines[i], []byte{'\r'})
			out = append(out, grepLine{
				lineNum: i + 1,
				text:    string(clean),
				isMatch: isMatchSet[i],
			})
			lastEmitted = i
		}
	}

	return grepFileResult{
		relPath: relSlash,
		lines:   out,
		matches: len(matchIndices),
	}, nil
}
