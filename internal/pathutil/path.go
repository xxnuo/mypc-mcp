package pathutil

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

const narrowNoBreakSpace = "\u202F"

var macOSAmPmRe = regexp.MustCompile(`(?i) (AM|PM)\.`)

// normalizeUnicodeSpaces replaces special Unicode whitespace characters with regular ASCII space.
func normalizeUnicodeSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '\u00A0', '\u2000', '\u2001', '\u2002', '\u2003', '\u2004', '\u2005',
			'\u2006', '\u2007', '\u2008', '\u2009', '\u200A', '\u202F', '\u205F', '\u3000':
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Expand normalizes a path input by trimming a leading '@' prefix, normalizing
// special Unicode spaces, and expanding a leading '~' home directory prefix.
func Expand(inputPath string) (string, error) {
	p := strings.TrimPrefix(inputPath, "@")
	p = normalizeUnicodeSpaces(p)

	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, p[2:]), nil
	}
	return p, nil
}

// IsAbsoluteOrHome reports whether inputPath is an absolute path or starts with '~'.
func IsAbsoluteOrHome(inputPath string) bool {
	p := strings.TrimPrefix(strings.TrimSpace(inputPath), "@")
	p = normalizeUnicodeSpaces(p)
	if p == "" {
		return false
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return true
	}
	return filepath.IsAbs(p)
}

// Resolve resolves inputPath relative to baseDir and returns an absolute cleaned path.
func Resolve(baseDir, inputPath string) (string, error) {
	if strings.TrimSpace(inputPath) == "" {
		if baseDir == "" {
			return os.Getwd()
		}
		return filepath.Abs(baseDir)
	}

	expanded, err := Expand(inputPath)
	if err != nil {
		return "", err
	}

	if filepath.IsAbs(expanded) {
		return filepath.Abs(filepath.Clean(expanded))
	}

	if baseDir == "" {
		baseDir, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	return filepath.Abs(filepath.Join(baseDir, expanded))
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ResolveRead resolves a path for reading, trying macOS screenshot/NFD/curly-quote
// filename variants if the exact path does not exist.
func ResolveRead(baseDir, inputPath string) (string, error) {
	resolved, err := Resolve(baseDir, inputPath)
	if err != nil {
		return "", err
	}
	if fileExists(resolved) {
		return resolved, nil
	}

	amPmVariant := macOSAmPmRe.ReplaceAllString(resolved, narrowNoBreakSpace+"$1.")
	if amPmVariant != resolved && fileExists(amPmVariant) {
		return amPmVariant, nil
	}

	nfdVariant := norm.NFD.String(resolved)
	if nfdVariant != resolved && fileExists(nfdVariant) {
		return nfdVariant, nil
	}

	curlyVariant := strings.ReplaceAll(resolved, "'", "\u2019")
	if curlyVariant != resolved && fileExists(curlyVariant) {
		return curlyVariant, nil
	}

	nfdCurlyVariant := strings.ReplaceAll(nfdVariant, "'", "\u2019")
	if nfdCurlyVariant != resolved && fileExists(nfdCurlyVariant) {
		return nfdCurlyVariant, nil
	}

	return resolved, nil
}
