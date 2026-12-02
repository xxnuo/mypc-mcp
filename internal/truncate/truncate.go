package truncate

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

const (
	DefaultMaxLines   = 2000
	DefaultMaxBytes   = 50 * 1024 // 50KB
	GrepMaxLineLength = 500
)

// Result holds truncated content and metadata aligned with Pi's TruncationResult.
type Result struct {
	Content               string
	Truncated             bool
	TruncatedBy           string // "lines", "bytes", or ""
	TotalLines            int
	TotalBytes            int
	OutputLines           int
	OutputBytes           int
	LastLinePartial       bool
	FirstLineExceedsLimit bool
	MaxLines              int
	MaxBytes              int
	LastLineBytes         int
}

// FormatSize formats a byte count in human-readable form (e.g. 50.0KB, 1.2MB).
func FormatSize(bytes int) string {
	if bytes < 1024 {
		return fmt.Sprintf("%dB", bytes)
	}
	if bytes < 1024*1024 {
		return fmt.Sprintf("%.1fKB", float64(bytes)/1024)
	}
	return fmt.Sprintf("%.1fMB", float64(bytes)/(1024*1024))
}

func splitLinesForCounting(content string) []string {
	if len(content) == 0 {
		return nil
	}
	lines := strings.Split(content, "\n")
	if strings.HasSuffix(content, "\n") && len(lines) > 0 {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func isBlankLine(line string) bool {
	return strings.TrimSpace(line) == ""
}

// Head keeps up to maxLines and maxBytes from the start of content without
// returning partial lines.
func Head(content string, maxLines, maxBytes int) Result {
	if maxLines <= 0 {
		maxLines = DefaultMaxLines
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}

	totalBytes := len(content)
	lines := splitLinesForCounting(content)
	totalLines := len(lines)

	if totalLines <= maxLines && totalBytes <= maxBytes {
		return Result{
			Content:     content,
			TotalLines:  totalLines,
			TotalBytes:  totalBytes,
			OutputLines: totalLines,
			OutputBytes: totalBytes,
			MaxLines:    maxLines,
			MaxBytes:    maxBytes,
		}
	}

	if totalLines > 0 && len(lines[0]) > maxBytes {
		return Result{
			Truncated:             true,
			TruncatedBy:           "bytes",
			TotalLines:            totalLines,
			TotalBytes:            totalBytes,
			FirstLineExceedsLimit: true,
			MaxLines:              maxLines,
			MaxBytes:              maxBytes,
		}
	}

	out := make([]string, 0, min(totalLines, maxLines))
	outputBytesCount := 0
	truncatedBy := "lines"

	for i := 0; i < totalLines && i < maxLines; i++ {
		line := lines[i]
		lineBytes := len(line)
		if i > 0 {
			lineBytes++
		}
		if outputBytesCount+lineBytes > maxBytes {
			truncatedBy = "bytes"
			break
		}
		out = append(out, line)
		outputBytesCount += lineBytes
	}

	if len(out) >= maxLines && outputBytesCount <= maxBytes {
		truncatedBy = "lines"
	}

	outputContent := strings.Join(out, "\n")
	return Result{
		Content:     outputContent,
		Truncated:   true,
		TruncatedBy: truncatedBy,
		TotalLines:  totalLines,
		TotalBytes:  totalBytes,
		OutputLines: len(out),
		OutputBytes: len(outputContent),
		MaxLines:    maxLines,
		MaxBytes:    maxBytes,
	}
}

// Tail keeps up to maxLines and maxBytes from the end of content.
// Suitable for shell output where the end contains errors and final status.
func Tail(content string, maxLines, maxBytes int) Result {
	if maxLines <= 0 {
		maxLines = DefaultMaxLines
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}

	totalBytes := len(content)
	lines := splitLinesForCounting(content)
	totalLines := len(lines)

	if totalLines <= maxLines && totalBytes <= maxBytes {
		return Result{
			Content:     content,
			TotalLines:  totalLines,
			TotalBytes:  totalBytes,
			OutputLines: totalLines,
			OutputBytes: totalBytes,
			MaxLines:    maxLines,
			MaxBytes:    maxBytes,
		}
	}

	rev := make([]string, 0, min(totalLines, maxLines))
	outputBytesCount := 0
	truncatedBy := "lines"
	lastLinePartial := false
	lastLineBytes := 0

	for i := totalLines - 1; i >= 0 && len(rev) < maxLines; i-- {
		line := lines[i]
		sep := 0
		if len(rev) > 0 {
			sep = 1
		}
		lineBytes := len(line) + sep
		if outputBytesCount+lineBytes > maxBytes {
			truncatedBy = "bytes"
			remainingBytes := maxBytes - outputBytesCount - sep
			if len(rev) == 0 || (!isBlankLine(line) && allBlank(rev) && remainingBytes > 0) {
				if remainingBytes > 0 {
					part := sliceTailBytesUTF8(line, remainingBytes)
					rev = append(rev, part)
					outputBytesCount += len(part) + sep
				}
				lastLinePartial = true
				lastLineBytes = len(line)
			}
			break
		}
		rev = append(rev, line)
		outputBytesCount += lineBytes
	}

	if len(rev) >= maxLines && outputBytesCount <= maxBytes {
		truncatedBy = "lines"
	}

	// Reverse rev into chronological order.
	for l, r := 0, len(rev)-1; l < r; l, r = l+1, r-1 {
		rev[l], rev[r] = rev[r], rev[l]
	}

	outputContent := strings.Join(rev, "\n")
	return Result{
		Content:         outputContent,
		Truncated:       true,
		TruncatedBy:     truncatedBy,
		TotalLines:      totalLines,
		TotalBytes:      totalBytes,
		OutputLines:     len(rev),
		OutputBytes:     len(outputContent),
		LastLinePartial: lastLinePartial,
		MaxLines:        maxLines,
		MaxBytes:        maxBytes,
		LastLineBytes:   lastLineBytes,
	}
}

func allBlank(lines []string) bool {
	for _, l := range lines {
		if !isBlankLine(l) {
			return false
		}
	}
	return true
}

func sliceTailBytesUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// Line truncates a single line to maxChars runes, appending "... [truncated]".
func Line(line string, maxChars int) (string, bool) {
	if maxChars <= 0 {
		maxChars = GrepMaxLineLength
	}
	if utf8.RuneCountInString(line) <= maxChars {
		return line, false
	}
	count := 0
	for idx := range line {
		if count == maxChars {
			return line[:idx] + "... [truncated]", true
		}
		count++
	}
	return line, false
}

// SaveTemp writes full output to a temporary log file and returns its path.
func SaveTemp(prefix, content string) (string, error) {
	f, err := os.CreateTemp("", prefix+"-*.log")
	if err != nil {
		return "", err
	}
	path := f.Name()
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return path, nil
}
