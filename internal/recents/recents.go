// Package recents persists the list of recently opened Maven projects so the
// UI can offer them for quick re-opening on startup.
package recents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// MaxRecent is the maximum number of recent projects retained.
const MaxRecent = 10

// Project describes a single recently opened project entry.
type Project struct {
	Path       string    `json:"path"`        // absolute project root directory
	Name       string    `json:"name"`        // display name (artifactId or dir base)
	GroupID    string    `json:"group_id"`    // maven groupId, if known
	ArtifactID string    `json:"artifact_id"` // maven artifactId, if known
	LastUsed   time.Time `json:"last_used"`   // last time the project was opened
}

// Store loads and saves the recent-projects list from a JSON file under the
// user's per-user config directory (e.g. ~/Library/Application Support/gojava).
type Store struct {
	path string
}

// New returns a Store backed by the default config location.
func New() *Store {
	return &Store{path: defaultPath()}
}

// NewWithPath returns a Store backed by an explicit file path. Useful for
// tests.
func NewWithPath(p string) *Store {
	return &Store{path: p}
}

// Load reads the persisted list. Returns an empty slice when the file is
// missing or unreadable (the UI treats this as "no recents yet").
func (s *Store) Load() []Project {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil
	}
	var ps []Project
	if err := json.Unmarshal(data, &ps); err != nil {
		return nil
	}
	return ps
}

// Save writes the list, truncating to MaxRecent. Missing parent directories
// are created on demand.
func (s *Store) Save(ps []Project) error {
	if len(ps) > MaxRecent {
		ps = ps[:MaxRecent]
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0o644)
}

// Add inserts or moves p to the front of the list (keyed by absolute path),
// stamps its LastUsed to now, trims to MaxRecent, persists, and returns the
// resulting list. A save failure is silent: recents are best-effort.
func (s *Store) Add(p Project) []Project {
	ps := s.Load()
	abs, err := filepath.Abs(p.Path)
	if err == nil {
		p.Path = abs
	}
	if p.LastUsed.IsZero() {
		p.LastUsed = time.Now()
	}
	filtered := ps[:0]
	for _, e := range ps {
		if !samePath(e.Path, p.Path) {
			filtered = append(filtered, e)
		}
	}
	filtered = append(filtered, p)
	sort.Slice(filtered, func(i, j int) bool {
		return filtered[i].LastUsed.After(filtered[j].LastUsed)
	})
	if len(filtered) > MaxRecent {
		filtered = filtered[:MaxRecent]
	}
	_ = s.Save(filtered)
	return filtered
}

// Remove deletes the entry matching path (if any) and persists the result.
func (s *Store) Remove(path string) []Project {
	ps := s.Load()
	kept := ps[:0]
	for _, e := range ps {
		if !samePath(e.Path, path) {
			kept = append(kept, e)
		}
	}
	_ = s.Save(kept)
	return kept
}

func samePath(a, b string) bool {
	aa, erra := filepath.Abs(a)
	bb, errb := filepath.Abs(b)
	if errra := erra; errra == nil && errb == nil {
		return aa == bb
	}
	return a == b
}

// defaultPath returns the JSON file location under the user config dir.
func defaultPath() string {
	base := os.Getenv("GOJAVA_CONFIG_DIR")
	if base == "" {
		if cd, err := os.UserConfigDir(); err == nil {
			base = filepath.Join(cd, "gojava")
		} else if hd, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(hd, ".config", "gojava")
		} else {
			base = "."
		}
	}
	return filepath.Join(base, "recents.json")
}
