package project

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadMultiModule verifies that sources in nested Maven modules are
// discovered and that all src/main/java roots are collected.
func TestLoadMultiModule(t *testing.T) {
	root := t.TempDir()

	// parent pom + two modules
	parent := `<?xml version="1.0" encoding="UTF-8"?>
<project xmlns="http://maven.apache.org/POM/4.0.0">
    <modelVersion>4.0.0</modelVersion>
    <groupId>com.ex</groupId>
    <artifactId>parent</artifactId>
    <version>1</version>
    <packaging>pom</packaging>
</project>`
	if err := os.WriteFile(filepath.Join(root, "pom.xml"), []byte(parent), 0o644); err != nil {
		t.Fatal(err)
	}

	mkModule := func(mod, pkg, cls string) {
		dir := filepath.Join(root, mod, "src", "main", "java", filepath.FromSlash(pkg))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		src := "package " + pkg + ";\npublic class " + cls + " {\n  public static void main(String[] a) {}\n}\n"
		if err := os.WriteFile(filepath.Join(dir, cls+".java"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		pom := `<project xmlns="http://maven.apache.org/POM/4.0.0"><modelVersion>4.0.0</modelVersion><artifactId>` + mod + `</artifactId></project>`
		if err := os.WriteFile(filepath.Join(root, mod, "pom.xml"), []byte(pom), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mkModule("core", "com.ex.core", "CoreApp")
	mkModule("web", "com.ex.web", "WebApp")

	m, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(m.Sources) != 2 {
		t.Fatalf("expected 2 sources, got %d: %+v", len(m.Sources), m.Sources)
	}
	if len(m.SourceRoots) != 2 {
		t.Fatalf("expected 2 source roots, got %d: %+v", len(m.SourceRoots), m.SourceRoots)
	}

	found := map[string]bool{}
	for _, s := range m.Sources {
		found[s.FQN] = true
	}
	if !found["com.ex.core.CoreApp"] || !found["com.ex.web.WebApp"] {
		t.Fatalf("missing expected FQNs; got %v", found)
	}

	// main class detection should find one of the main methods.
	if m.MainClass == "" {
		t.Fatalf("main class not detected")
	}
}
