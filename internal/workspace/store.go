package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/xxnuo/mypc-mcp/internal/pathutil"
)

var validIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// Entry describes an active workspace handle mapping.
type Entry struct {
	ID   string
	Path string
}

// Options configures a workspace Store.
type Options struct {
	DefaultDir         string
	FilePath           string
	DisablePersistence bool
}

type persistedState struct {
	Workspaces map[string]string `json:"workspaces"`
}

// Store manages persistent named workspace directory handles in a thread-safe manner.
type Store struct {
	mu         sync.RWMutex
	defaultDir string
	filePath   string
	byID       map[string]string
	byPath     map[string]string
}

func defaultWorkspaceFilePath() (string, error) {
	cfgDir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(cfgDir) == "" {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return "", homeErr
		}
		cfgDir = filepath.Join(home, ".config")
	}
	return filepath.Join(cfgDir, "mypc-mcp", "workspaces.json"), nil
}

// New creates a workspace Store and loads any persisted workspaces from disk.
func New(opts Options) (*Store, error) {
	var absDefault string
	if strings.TrimSpace(opts.DefaultDir) != "" {
		var err error
		absDefault, err = filepath.Abs(opts.DefaultDir)
		if err != nil {
			return nil, err
		}
	}

	var filePath string
	if !opts.DisablePersistence {
		if strings.TrimSpace(opts.FilePath) != "" {
			var err error
			filePath, err = pathutil.Resolve("", opts.FilePath)
			if err != nil {
				return nil, err
			}
		} else {
			var err error
			filePath, err = defaultWorkspaceFilePath()
			if err != nil {
				return nil, err
			}
		}
	}

	s := &Store{
		defaultDir: absDefault,
		filePath:   filePath,
		byID:       make(map[string]string),
		byPath:     make(map[string]string),
	}

	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	if s.filePath == "" {
		return nil
	}
	data, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	var st persistedState
	if err := json.Unmarshal(data, &st); err != nil {
		fmt.Fprintf(os.Stderr, "mypc-mcp: warning: ignoring malformed workspace file %s: %v\n", s.filePath, err)
		return nil
	}
	if st.Workspaces == nil {
		return nil
	}

	ids := make([]string, 0, len(st.Workspaces))
	for id := range st.Workspaces {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		dir := st.Workspaces[id]
		if !validIDPattern.MatchString(id) || strings.TrimSpace(dir) == "" {
			continue
		}
		absDir, absErr := filepath.Abs(dir)
		if absErr != nil {
			continue
		}
		s.byID[id] = absDir
		if _, exists := s.byPath[absDir]; !exists {
			s.byPath[absDir] = id
		}
	}
	return nil
}

// saveLocked persists the current workspace mappings to disk. Caller must hold s.mu.
func (s *Store) saveLocked() error {
	if s.filePath == "" {
		return nil
	}
	dir := filepath.Dir(s.filePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	st := persistedState{
		Workspaces: make(map[string]string, len(s.byID)),
	}
	for id, p := range s.byID {
		st.Workspaces[id] = p
	}
	payload, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	tmp, err := os.CreateTemp(dir, ".workspaces-*.json")
	if err != nil {
		return os.WriteFile(s.filePath, payload, 0o600)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.filePath); err != nil {
		return os.WriteFile(s.filePath, payload, 0o600)
	}
	cleanup = false
	return nil
}

// DefaultDir returns the fallback base directory if configured, or empty in strict mode.
func (s *Store) DefaultDir() string {
	return s.defaultDir
}

// FilePath returns the persistence file path, or empty if persistence is disabled.
func (s *Store) FilePath() string {
	return s.filePath
}

// Open registers a directory as a persistent workspace handle and returns its ID and absolute path.
func (s *Store) Open(pathInput, requestedID string) (id string, absDir string, created bool, err error) {
	if strings.TrimSpace(pathInput) == "" {
		return "", "", false, fmt.Errorf("path is required to open a workspace")
	}
	if s.defaultDir == "" && !pathutil.IsAbsoluteOrHome(pathInput) {
		return "", "", false, fmt.Errorf("workspace path %q must be an absolute or ~/ path when no --cwd default is configured", pathInput)
	}

	resolved, err := pathutil.Resolve(s.defaultDir, pathInput)
	if err != nil {
		return "", "", false, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", "", false, fmt.Errorf("workspace directory not found: %s", resolved)
	}
	if !info.IsDir() {
		return "", "", false, fmt.Errorf("workspace path is not a directory: %s", resolved)
	}

	reqID := strings.TrimSpace(requestedID)
	if reqID != "" && !validIDPattern.MatchString(reqID) {
		return "", "", false, fmt.Errorf("invalid workspace ID %q (allowed: A-Z, a-z, 0-9, ., _, -; max 64 chars)", reqID)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if reqID != "" {
		if existingPath, exists := s.byID[reqID]; exists {
			if existingPath == resolved {
				return reqID, resolved, false, nil
			}
			return "", "", false, fmt.Errorf("workspace ID %q is already bound to %s", reqID, existingPath)
		}
		s.byID[reqID] = resolved
		if _, hasPath := s.byPath[resolved]; !hasPath {
			s.byPath[resolved] = reqID
		}
		if err := s.saveLocked(); err != nil {
			delete(s.byID, reqID)
			if s.byPath[resolved] == reqID {
				delete(s.byPath, resolved)
			}
			return "", "", false, err
		}
		return reqID, resolved, true, nil
	}

	if existingID, ok := s.byPath[resolved]; ok {
		return existingID, resolved, false, nil
	}

	slug := deriveSlug(resolved)
	candidate := slug
	for n := 2; ; n++ {
		if _, exists := s.byID[candidate]; !exists {
			break
		}
		candidate = slug + "-" + strconv.Itoa(n)
	}

	s.byID[candidate] = resolved
	s.byPath[resolved] = candidate
	if err := s.saveLocked(); err != nil {
		delete(s.byID, candidate)
		delete(s.byPath, resolved)
		return "", "", false, err
	}
	return candidate, resolved, true, nil
}

func deriveSlug(absDir string) string {
	base := filepath.Base(absDir)
	var b strings.Builder
	b.Grow(len(base))
	for _, r := range base {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" || slug == "." || slug == ".." {
		slug = "ws"
	}
	if len(slug) > 48 {
		slug = slug[:48]
	}
	return slug
}

func (s *Store) lookupLocked(id string) (string, error) {
	dir, ok := s.byID[id]
	if ok {
		return dir, nil
	}
	if len(s.byID) == 0 {
		return "", fmt.Errorf("unknown workspace %q (no open workspaces; call workspace(path=...) first)", id)
	}
	ids := make([]string, 0, len(s.byID))
	for k := range s.byID {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	return "", fmt.Errorf("unknown workspace %q (active workspaces: %s; call workspace(path=...) first)", id, strings.Join(ids, ", "))
}

func (s *Store) activeHintLocked() string {
	if len(s.byID) == 0 {
		return `Call workspace(path="...") first.`
	}
	ids := make([]string, 0, len(s.byID))
	for k := range s.byID {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	return fmt.Sprintf(`Active workspaces: %s. Pass workspace="<id>" or call workspace(path="...") first.`, strings.Join(ids, ", "))
}

// ResolvePath resolves a file or target path against workspaceID, allowing direct
// absolute or ~/ paths without a workspace, and requiring a workspace for relative
// paths when no DefaultDir is configured.
func (s *Store) ResolvePath(workspaceID, inputPath string, forRead bool) (string, error) {
	wsID := strings.TrimSpace(workspaceID)
	if wsID != "" {
		s.mu.RLock()
		baseDir, err := s.lookupLocked(wsID)
		s.mu.RUnlock()
		if err != nil {
			return "", err
		}
		if info, statErr := os.Stat(baseDir); statErr != nil || !info.IsDir() {
			return "", fmt.Errorf("workspace %q directory is unavailable: %s", wsID, baseDir)
		}
		if forRead {
			return pathutil.ResolveRead(baseDir, inputPath)
		}
		return pathutil.Resolve(baseDir, inputPath)
	}

	if strings.TrimSpace(inputPath) != "" && pathutil.IsAbsoluteOrHome(inputPath) {
		if forRead {
			return pathutil.ResolveRead("", inputPath)
		}
		return pathutil.Resolve("", inputPath)
	}

	if s.defaultDir != "" {
		if forRead {
			return pathutil.ResolveRead(s.defaultDir, inputPath)
		}
		return pathutil.Resolve(s.defaultDir, inputPath)
	}

	s.mu.RLock()
	hint := s.activeHintLocked()
	s.mu.RUnlock()
	if strings.TrimSpace(inputPath) == "" {
		return "", fmt.Errorf("a workspace ID or an absolute / ~/ path is required. %s", hint)
	}
	return "", fmt.Errorf("relative path %q requires a workspace ID (or pass an absolute / ~/ path). %s", inputPath, hint)
}

// ResolveDir resolves a directory path (for ls, find, grep, bash cwd) under the
// same strict rules as ResolvePath.
func (s *Store) ResolveDir(workspaceID, dirInput string) (string, error) {
	return s.ResolvePath(workspaceID, dirInput, false)
}

// List returns all open workspace handles sorted by ID.
func (s *Store) List() []Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries := make([]Entry, 0, len(s.byID))
	for id, p := range s.byID {
		entries = append(entries, Entry{ID: id, Path: p})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].ID < entries[j].ID
	})
	return entries
}

// Close removes a workspace handle by ID and persists the updated state.
func (s *Store) Close(id string) (bool, error) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return false, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	dir, ok := s.byID[trimmed]
	if !ok {
		return false, nil
	}
	delete(s.byID, trimmed)

	prevByPath, hadByPath := s.byPath[dir]
	if hadByPath && prevByPath == trimmed {
		delete(s.byPath, dir)
		var remaining []string
		for k, v := range s.byID {
			if v == dir {
				remaining = append(remaining, k)
			}
		}
		if len(remaining) > 0 {
			sort.Strings(remaining)
			s.byPath[dir] = remaining[0]
		}
	}

	if err := s.saveLocked(); err != nil {
		s.byID[trimmed] = dir
		if hadByPath {
			s.byPath[dir] = prevByPath
		}
		return false, err
	}
	return true, nil
}
