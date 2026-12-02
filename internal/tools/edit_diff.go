package tools

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/aymanbagabas/go-udiff"
	"golang.org/x/text/unicode/norm"
)

// EditItem represents one targeted search-and-replace operation.
type EditItem struct {
	OldText string `json:"oldText" jsonschema:"Exact text for one targeted replacement. It must be unique in the original file and must not overlap with any other edits[].oldText in the same call."`
	NewText string `json:"newText" jsonschema:"Replacement text for this targeted edit."`
}

type textReplacement struct {
	editIndex   int
	matchIndex  int
	matchLength int
	newText     string
}

type lineSpan struct {
	start int
	end   int
}

func splitBOM(raw string) (bom string, text string) {
	const utf8BOM = "\xEF\xBB\xBF"
	if strings.HasPrefix(raw, utf8BOM) {
		return utf8BOM, raw[len(utf8BOM):]
	}
	return "", raw
}

func normalizeToLF(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

func normalizeForFuzzyMatch(text string) string {
	nfkc := norm.NFKC.String(text)
	lines := strings.Split(nfkc, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r\v\f")
	}
	joined := strings.Join(lines, "\n")

	var b strings.Builder
	b.Grow(len(joined))
	for _, r := range joined {
		switch r {
		case '\u2018', '\u2019', '\u201A', '\u201B':
			b.WriteByte('\'')
		case '\u201C', '\u201D', '\u201E', '\u201F':
			b.WriteByte('"')
		case '\u2010', '\u2011', '\u2012', '\u2013', '\u2014', '\u2015', '\u2212':
			b.WriteByte('-')
		case '\u00A0', '\u2002', '\u2003', '\u2004', '\u2005', '\u2006', '\u2007',
			'\u2008', '\u2009', '\u200A', '\u202F', '\u205F', '\u3000':
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

type fuzzyMatchResult struct {
	found         bool
	index         int
	matchLength   int
	usedFuzzy     bool
	contentForRep string
}

func fuzzyFindText(content, oldText string) fuzzyMatchResult {
	if idx := strings.Index(content, oldText); idx >= 0 {
		return fuzzyMatchResult{
			found:         true,
			index:         idx,
			matchLength:   len(oldText),
			usedFuzzy:     false,
			contentForRep: content,
		}
	}

	fuzzyContent := normalizeForFuzzyMatch(content)
	fuzzyOld := normalizeForFuzzyMatch(oldText)
	if idx := strings.Index(fuzzyContent, fuzzyOld); idx >= 0 {
		return fuzzyMatchResult{
			found:         true,
			index:         idx,
			matchLength:   len(fuzzyOld),
			usedFuzzy:     true,
			contentForRep: fuzzyContent,
		}
	}

	return fuzzyMatchResult{contentForRep: content}
}

func countFuzzyOccurrences(content, oldText string) int {
	fuzzyContent := normalizeForFuzzyMatch(content)
	fuzzyOld := normalizeForFuzzyMatch(oldText)
	if fuzzyOld == "" {
		return 0
	}
	return strings.Count(fuzzyContent, fuzzyOld)
}

func getLineSpans(content string) []lineSpan {
	if content == "" {
		return nil
	}
	var spans []lineSpan
	start := 0
	for i := 0; i < len(content); i++ {
		if content[i] == '\n' {
			spans = append(spans, lineSpan{start: start, end: i + 1})
			start = i + 1
		}
	}
	if start < len(content) {
		spans = append(spans, lineSpan{start: start, end: len(content)})
	}
	return spans
}

func getReplacementLineRange(lines []lineSpan, rep textReplacement) (int, int, error) {
	repStart := rep.matchIndex
	repEnd := rep.matchIndex + rep.matchLength

	startLine := -1
	for i, l := range lines {
		if repStart >= l.start && repStart < l.end {
			startLine = i
			break
		}
	}
	if startLine == -1 {
		return 0, 0, fmt.Errorf("replacement range is outside the base content")
	}

	endLine := startLine
	for endLine < len(lines) && lines[endLine].end < repEnd {
		endLine++
	}
	if endLine >= len(lines) {
		return 0, 0, fmt.Errorf("replacement range is outside the base content")
	}
	return startLine, endLine + 1, nil
}

func applyReplacements(content string, replacements []textReplacement, offset int) string {
	result := content
	for i := len(replacements) - 1; i >= 0; i-- {
		rep := replacements[i]
		idx := rep.matchIndex - offset
		result = result[:idx] + rep.newText + result[idx+rep.matchLength:]
	}
	return result
}

func widenReplacementsToLines(originalContent, baseContent string, replacements []textReplacement) ([]textReplacement, error) {
	origLines := getLineSpans(originalContent)
	baseLines := getLineSpans(baseContent)
	if len(origLines) != len(baseLines) {
		return nil, fmt.Errorf("cannot preserve unchanged lines because the base content has a different line count")
	}

	type lineGroup struct {
		startLine    int
		endLine      int
		replacements []textReplacement
	}

	sorted := make([]textReplacement, len(replacements))
	copy(sorted, replacements)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].matchIndex < sorted[j].matchIndex
	})

	var groups []lineGroup
	for _, rep := range sorted {
		sl, el, err := getReplacementLineRange(baseLines, rep)
		if err != nil {
			return nil, err
		}
		if len(groups) > 0 && sl < groups[len(groups)-1].endLine {
			if el > groups[len(groups)-1].endLine {
				groups[len(groups)-1].endLine = el
			}
			groups[len(groups)-1].replacements = append(groups[len(groups)-1].replacements, rep)
			continue
		}
		groups = append(groups, lineGroup{
			startLine:    sl,
			endLine:      el,
			replacements: []textReplacement{rep},
		})
	}

	widened := make([]textReplacement, 0, len(groups))
	for _, g := range groups {
		baseStart := baseLines[g.startLine].start
		baseEnd := baseLines[g.endLine-1].end
		origStart := origLines[g.startLine].start
		origEnd := origLines[g.endLine-1].end
		widened = append(widened, textReplacement{
			matchIndex:  origStart,
			matchLength: origEnd - origStart,
			newText:     applyReplacements(baseContent[baseStart:baseEnd], g.replacements, baseStart),
		})
	}
	return widened, nil
}

func getLineEndingAt(content string, offset int) string {
	lineFeed := -1
	if offset <= len(content) {
		if idx := strings.IndexByte(content[offset:], '\n'); idx >= 0 {
			lineFeed = offset + idx
		}
	}
	if lineFeed == -1 {
		searchEnd := min(offset, len(content))
		lineFeed = strings.LastIndexByte(content[:searchEnd], '\n')
	}
	if lineFeed == -1 {
		if strings.Contains(content, "\r") {
			return "\r"
		}
		return "\n"
	}
	if lineFeed > 0 && content[lineFeed-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

func applyReplacementsToOriginal(originalContent string, replacements []textReplacement) string {
	crlfBefore := 0
	nextCrlf := strings.Index(originalContent, "\r\n")
	toOriginal := func(offset int) int {
		for nextCrlf != -1 && nextCrlf-crlfBefore < offset {
			crlfBefore++
			if next := strings.Index(originalContent[nextCrlf+2:], "\r\n"); next >= 0 {
				nextCrlf = nextCrlf + 2 + next
			} else {
				nextCrlf = -1
			}
		}
		return offset + crlfBefore
	}

	var b strings.Builder
	endsWithCR := false
	push := func(part string) {
		if part == "" {
			return
		}
		if endsWithCR && part[0] == '\n' {
			b.WriteByte('\n')
		}
		b.WriteString(part)
		endsWithCR = part[len(part)-1] == '\r'
	}

	position := 0
	for _, rep := range replacements {
		start := toOriginal(rep.matchIndex)
		push(originalContent[position:start])
		ending := getLineEndingAt(originalContent, start)
		if ending == "\n" {
			push(rep.newText)
		} else {
			push(strings.ReplaceAll(rep.newText, "\n", ending))
		}
		position = toOriginal(rep.matchIndex + rep.matchLength)
	}
	push(originalContent[position:])
	return b.String()
}

func applyEditsToNormalizedContent(normalizedContent string, edits []EditItem, path string) (string, string, []textReplacement, error) {
	normEdits := make([]EditItem, len(edits))
	for i, e := range edits {
		oldLF := normalizeToLF(e.OldText)
		if oldLF == "" {
			if len(edits) == 1 {
				return "", "", nil, fmt.Errorf("oldText must not be empty in %s", path)
			}
			return "", "", nil, fmt.Errorf("edits[%d].oldText must not be empty in %s", i, path)
		}
		normEdits[i] = EditItem{
			OldText: oldLF,
			NewText: normalizeToLF(e.NewText),
		}
	}

	usedFuzzy := false
	for _, e := range normEdits {
		m := fuzzyFindText(normalizedContent, e.OldText)
		if m.usedFuzzy {
			usedFuzzy = true
			break
		}
	}

	repBase := normalizedContent
	if usedFuzzy {
		repBase = normalizeForFuzzyMatch(normalizedContent)
	}

	matched := make([]textReplacement, 0, len(normEdits))
	for i, e := range normEdits {
		m := fuzzyFindText(repBase, e.OldText)
		if !m.found {
			if len(normEdits) == 1 {
				return "", "", nil, fmt.Errorf("could not find the exact text in %s. The old text must match exactly including all whitespace and newlines", path)
			}
			return "", "", nil, fmt.Errorf("could not find edits[%d] in %s. The oldText must match exactly including all whitespace and newlines", i, path)
		}

		occ := countFuzzyOccurrences(repBase, e.OldText)
		if occ > 1 {
			if len(normEdits) == 1 {
				return "", "", nil, fmt.Errorf("found %d occurrences of the text in %s. The text must be unique. Please provide more context to make it unique", occ, path)
			}
			return "", "", nil, fmt.Errorf("found %d occurrences of edits[%d] in %s. Each oldText must be unique. Please provide more context to make it unique", occ, i, path)
		}

		matched = append(matched, textReplacement{
			editIndex:   i,
			matchIndex:  m.index,
			matchLength: m.matchLength,
			newText:     e.NewText,
		})
	}

	sort.Slice(matched, func(i, j int) bool {
		return matched[i].matchIndex < matched[j].matchIndex
	})
	for i := 1; i < len(matched); i++ {
		prev := matched[i-1]
		curr := matched[i]
		if prev.matchIndex+prev.matchLength > curr.matchIndex {
			return "", "", nil, fmt.Errorf("edits[%d] and edits[%d] overlap in %s. Merge them into one edit or target disjoint regions", prev.editIndex, curr.editIndex, path)
		}
	}

	replacements := matched
	if usedFuzzy {
		var err error
		replacements, err = widenReplacementsToLines(normalizedContent, repBase, matched)
		if err != nil {
			return "", "", nil, err
		}
	}

	newContent := applyReplacements(normalizedContent, replacements, 0)
	if normalizedContent == newContent {
		if len(normEdits) == 1 {
			return "", "", nil, fmt.Errorf("no changes made to %s. The replacement produced identical content", path)
		}
		return "", "", nil, fmt.Errorf("no changes made to %s. The replacements produced identical content", path)
	}

	return normalizedContent, newContent, replacements, nil
}

func generateEditDiff(path, baseContent, newContent string) string {
	// Ensure valid UTF-8 labels and compute unified diff via Myers diff.
	_ = utf8.ValidString(path)
	return udiff.Unified(path, path, baseContent, newContent)
}
