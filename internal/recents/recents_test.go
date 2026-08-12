package recents

import (
	"path/filepath"
	"testing"
	"time"
)

func TestAddDedupesByPathAndBumpsToTop(t *testing.T) {
	s := NewWithPath(t.TempDir() + "/recents.json")

	first := s.Add(Project{Path: t.TempDir(), ArtifactID: "alpha"})
	if len(first) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(first))
	}
	secondDir := t.TempDir()
	got := s.Add(Project{Path: secondDir, ArtifactID: "beta"})
	if len(got) != 2 || got[0].ArtifactID != "beta" {
		t.Fatalf("expected newest entry on top, got %#v", got)
	}

	// Re-adding the same path should move it to the top, not duplicate it.
	again := s.Add(Project{Path: first[0].Path, ArtifactID: "alpha"})
	if len(again) != 2 {
		t.Fatalf("expected 2 entries after bump, got %d (%#v)", len(again), again)
	}
	if again[0].ArtifactID != "alpha" {
		t.Fatalf("expected bumped entry on top, got %#v", again)
	}
}

func TestAddTrimsToMaxRecent(t *testing.T) {
	s := NewWithPath(t.TempDir() + "/recents.json")
	var last []Project
	for i := 0; i < MaxRecent+5; i++ {
		// Use distinct timestamps so ordering by LastUsed is stable.
		last = s.Add(Project{
			Path:       filepath.Join(t.TempDir(), "p"+string(rune('a'+i))),
			ArtifactID: string(rune('a' + i)),
			LastUsed:   time.Unix(int64(i), 0),
		})
	}
	if len(last) != MaxRecent {
		t.Fatalf("expected list trimmed to %d, got %d", MaxRecent, len(last))
	}
}

func TestLoadMissingReturnsNil(t *testing.T) {
	s := NewWithPath(t.TempDir() + "/does-not-exist.json")
	if ps := s.Load(); ps != nil {
		t.Fatalf("expected nil for missing file, got %#v", ps)
	}
}

func TestRemoveDeletesMatchingPath(t *testing.T) {
	dir := t.TempDir()
	s := NewWithPath(t.TempDir() + "/recents.json")
	s.Add(Project{Path: dir, ArtifactID: "keep"})
	other := t.TempDir()
	s.Add(Project{Path: other, ArtifactID: "gone"})

	kept := s.Remove(other)
	if len(kept) != 1 {
		t.Fatalf("expected 1 entry after remove, got %d", len(kept))
	}
	if kept[0].Path != dir {
		t.Fatalf("expected remaining entry to be %q, got %q", dir, kept[0].Path)
	}
	// Removing again is a no-op.
	if again := s.Remove(other); len(again) != 1 {
		t.Fatalf("re-remove should leave 1, got %d", len(again))
	}
}
