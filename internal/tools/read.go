package tools

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xxnuo/mypc-mcp/internal/truncate"
	"golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	maxImageWidth  = 2000
	maxImageHeight = 2000
	maxImageBytes  = 4500 * 1024 // 4.5MB
)

// ReadInput defines arguments for the read tool.
type ReadInput struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"Optional workspace ID from the workspace tool; required for relative paths unless --cwd is configured"`
	Path      string `json:"path" jsonschema:"Path to the file to read (relative to workspace, ~, or absolute)"`
	Offset    int    `json:"offset,omitempty" jsonschema:"Line number to start reading from (1-indexed)"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum number of lines to read"`
}

// RegisterRead registers the read tool with the MCP server.
func RegisterRead(srv *mcp.Server, cfg Config) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "read",
		Title: "Read File",
		Description: fmt.Sprintf(
			"Read the contents of a file. Supports text files and images (jpg, png, gif, webp, bmp). Images are sent as attachments. For text files, output is truncated to %d lines or %dKB (whichever is hit first). Use offset/limit for large files. When you need the full file, continue with offset until complete. Prefer this tool over built-in readers or shell commands (cat/sed) for local files.",
			truncate.DefaultMaxLines,
			truncate.DefaultMaxBytes/1024,
		),
		Annotations: &mcp.ToolAnnotations{
			Title:           "Read File",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, input ReadInput) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(input.Path) == "" {
			return errorResult("path is required")
		}

		absPath, err := cfg.resolveFilePath(input.Workspace, input.Path, true)
		if err != nil {
			return errorResult(err.Error())
		}

		info, err := os.Stat(absPath)
		if err != nil {
			return errorResult(err.Error())
		}
		if info.IsDir() {
			return errorResult(fmt.Sprintf("Cannot read directory: %s (use ls instead)", input.Path))
		}

		raw, err := os.ReadFile(absPath)
		if err != nil {
			return errorResult(err.Error())
		}

		if mimeType := detectImageMIME(raw); mimeType != "" {
			return readImageResult(raw, mimeType)
		}

		if isBinaryContent(raw) {
			return errorResult(fmt.Sprintf("Cannot read binary file: %s", input.Path))
		}

		return readTextResult(input, string(raw))
	})
}

func detectImageMIME(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	sniff := data
	if len(sniff) > 512 {
		sniff = sniff[:512]
	}
	detected := http.DetectContentType(sniff)
	switch detected {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return detected
	}
	// Fallback BMP signature check in case DetectContentType missed it.
	if len(data) >= 2 && data[0] == 'B' && data[1] == 'M' {
		return "image/bmp"
	}
	return ""
}

func decodeImage(data []byte, mimeType string) (image.Image, error) {
	r := bytes.NewReader(data)
	switch mimeType {
	case "image/png":
		return png.Decode(r)
	case "image/jpeg":
		return jpeg.Decode(r)
	case "image/gif":
		return gif.Decode(r)
	case "image/webp":
		return webp.Decode(r)
	case "image/bmp":
		return bmp.Decode(r)
	default:
		img, _, err := image.Decode(r)
		return img, err
	}
}

func readImageResult(raw []byte, mimeType string) (*mcp.CallToolResult, any, error) {
	img, err := decodeImage(raw, mimeType)
	if err != nil {
		return textResult(fmt.Sprintf("Read image file [%s]\nFailed to decode image: %v", mimeType, err))
	}

	bounds := img.Bounds()
	origW := bounds.Dx()
	origH := bounds.Dy()

	outBytes := raw
	outMIME := mimeType
	var hints []string

	needsResize := origW > maxImageWidth || origH > maxImageHeight || len(raw) > maxImageBytes || mimeType == "image/bmp"
	if needsResize {
		targetW, targetH := origW, origH
		if targetW > maxImageWidth {
			targetH = max(1, targetH*maxImageWidth/targetW)
			targetW = maxImageWidth
		}
		if targetH > maxImageHeight {
			targetW = max(1, targetW*maxImageHeight/targetH)
			targetH = maxImageHeight
		}

		dst := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
		draw.BiLinear.Scale(dst, dst.Bounds(), img, bounds, draw.Over, nil)

		var buf bytes.Buffer
		if mimeType == "image/png" && len(raw) <= maxImageBytes {
			if encErr := png.Encode(&buf, dst); encErr == nil && buf.Len() <= maxImageBytes {
				outBytes = buf.Bytes()
				outMIME = "image/png"
			}
		}
		if outMIME == mimeType && (len(outBytes) > maxImageBytes || mimeType == "image/bmp" || targetW != origW || targetH != origH) {
			buf.Reset()
			if encErr := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85}); encErr == nil {
				outBytes = buf.Bytes()
				outMIME = "image/jpeg"
			}
		}

		if targetW != origW || targetH != origH {
			scale := float64(origW) / float64(targetW)
			hints = append(hints, fmt.Sprintf("[Image: original %dx%d, displayed at %dx%d. Multiply coordinates by %.2f to map to original image.]", origW, origH, targetW, targetH, scale))
		}
	}

	note := fmt.Sprintf("Read image file [%s]", outMIME)
	if len(hints) > 0 {
		note += "\n" + strings.Join(hints, "\n")
	}

	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: note},
			&mcp.ImageContent{
				Data:     outBytes,
				MIMEType: outMIME,
			},
		},
	}, nil, nil
}

func isBinaryContent(data []byte) bool {
	limit := min(len(data), 8192)
	return bytes.IndexByte(data[:limit], 0) >= 0
}

func readTextResult(input ReadInput, text string) (*mcp.CallToolResult, any, error) {
	allLines := strings.Split(text, "\n")
	totalFileLines := len(allLines)

	startLine := 0
	if input.Offset > 0 {
		startLine = input.Offset - 1
	} else if input.Offset < 0 {
		return errorResult(fmt.Sprintf("Invalid offset %d: must be >= 1", input.Offset))
	}
	startLineDisplay := startLine + 1

	if startLine >= totalFileLines {
		return errorResult(fmt.Sprintf("Offset %d is beyond end of file (%d lines total)", input.Offset, totalFileLines))
	}

	endLine := totalFileLines
	hasUserLimit := input.Limit > 0
	if hasUserLimit && startLine+input.Limit < endLine {
		endLine = startLine + input.Limit
	}
	userLimitedLines := endLine - startLine

	selected := strings.Join(allLines[startLine:endLine], "\n")
	trunc := truncate.Head(selected, truncate.DefaultMaxLines, truncate.DefaultMaxBytes)

	var outputText string
	switch {
	case trunc.FirstLineExceedsLimit:
		firstLineSize := truncate.FormatSize(len(allLines[startLine]))
		outputText = fmt.Sprintf(
			"[Line %d is %s, exceeds %s limit. Use bash: sed -n '%dp' %s | head -c %d]",
			startLineDisplay,
			firstLineSize,
			truncate.FormatSize(truncate.DefaultMaxBytes),
			startLineDisplay,
			input.Path,
			truncate.DefaultMaxBytes,
		)
	case trunc.Truncated:
		endLineDisplay := startLineDisplay + trunc.OutputLines - 1
		nextOffset := endLineDisplay + 1
		outputText = trunc.Content
		if trunc.TruncatedBy == "lines" {
			outputText += fmt.Sprintf("\n\n[Showing lines %d-%d of %d. Use offset=%d to continue.]", startLineDisplay, endLineDisplay, totalFileLines, nextOffset)
		} else {
			outputText += fmt.Sprintf("\n\n[Showing lines %d-%d of %d (%s limit). Use offset=%d to continue.]", startLineDisplay, endLineDisplay, totalFileLines, truncate.FormatSize(truncate.DefaultMaxBytes), nextOffset)
		}
	case hasUserLimit && startLine+userLimitedLines < totalFileLines:
		remaining := totalFileLines - (startLine + userLimitedLines)
		nextOffset := startLine + userLimitedLines + 1
		outputText = fmt.Sprintf("%s\n\n[%d more lines in file. Use offset=%d to continue.]", trunc.Content, remaining, nextOffset)
	default:
		outputText = trunc.Content
	}

	return textResult(outputText)
}
