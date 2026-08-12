// Package project loads and inspects a Maven Java project so that the debugger
// can launch it and resolve sources for the jdb session.
package project

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Maven represents the minimal information about a Maven project we need.
type Maven struct {
	Root       string // project root directory
	GroupID    string
	ArtifactID string
	Version    string
	Packaging  string

	SrcDir      string // absolute path to root src/main/java (legacy single-module)
	ClassesDir  string // absolute path to root target/classes (compiled output)
	ResourceDir string // absolute path to src/main/resources

	// SourceRoots holds every src/main/java directory found in the tree
	// (supports multi-module projects). Used for jdb's -sourcepath.
	SourceRoots []string

	MainClass string // detected fully qualified main class

	Sources []SourceFile // discovered .java source files
}

// SourceFile describes a single .java file within the project.
type SourceFile struct {
	Path    string // absolute path
	Pkg     string // resolved package, e.g. com.example
	Name    string // simple class name
	FQN     string // fully qualified class name
	HasMain bool
}

// IsMaven reports whether dir looks like a Maven project (contains pom.xml).
func IsMaven(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "pom.xml"))
	return err == nil
}

// Load reads a Maven project from dir, returning the inspected project model.
func Load(dir string) (*Maven, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if !IsMaven(abs) {
		return nil, fmt.Errorf("%s is not a maven project (no pom.xml)", abs)
	}
	m := &Maven{
		Root:        abs,
		SrcDir:      filepath.Join(abs, "src", "main", "java"),
		ClassesDir:  filepath.Join(abs, "target", "classes"),
		ResourceDir: filepath.Join(abs, "src", "main", "resources"),
		Packaging:   "jar",
	}

	if err := m.loadPom(); err != nil {
		return nil, err
	}
	m.discoverSources()
	m.detectMainClass()

	return m, nil
}

// pomXML models the subset of pom.xml fields we read.
type pomXML struct {
	XMLName    xml.Name `xml:"project"`
	GroupID    string   `xml:"groupId"`
	ArtifactID string   `xml:"artifactId"`
	Version    string   `xml:"version"`
	Packaging  string   `xml:"packaging"`
}

func (m *Maven) loadPom() error {
	data, err := os.ReadFile(filepath.Join(m.Root, "pom.xml"))
	if err != nil {
		return err
	}
	var pom pomXML
	if err := xml.Unmarshal(data, &pom); err != nil {
		return fmt.Errorf("parse pom.xml: %w", err)
	}
	if pom.GroupID == "" {
		pom.GroupID = "unnamed"
	}
	if pom.Version == "" {
		pom.Version = "0.0.0"
	}
	m.GroupID = pom.GroupID
	m.ArtifactID = pom.ArtifactID
	m.Version = pom.Version
	if pom.Packaging != "" {
		m.Packaging = pom.Packaging
	}

	// mainClass is usually configured inside a plugin; do a tolerant text scan
	// rather than modelling every possible plugin.
	if mc := findFirst(data, mainClassRe); mc != "" {
		m.MainClass = mc
	}
	return nil
}

var mainClassRe = regexp.MustCompile(`<mainClass>\s*([^<]+?)\s*</mainClass>`)

func findFirst(data []byte, re *regexp.Regexp) string {
	if m := re.FindSubmatch(data); m != nil {
		return string(m[1])
	}
	return ""
}

var pkgRe = regexp.MustCompile(`^\s*package\s+([\w.]+)\s*;`)
var mainMethodRe = regexp.MustCompile(`(?:public|protected|private|static|\s)+\s*(?:static\s+)?(?:void|[\w.<>\[\]]+)\s+main\s*\(\s*String\b`)

// discoverSources walks the whole project tree (not just the root src/main/java)
// so that multi-module Maven projects are handled. It records every
// src/main/java directory as a source root and parses each .java file's package
// declaration and main-method presence.
func (m *Maven) discoverSources() {
	skipDirs := map[string]bool{
		"target": true, ".git": true, ".idea": true, "node_modules": true,
		".svn": true, "out": true, ".gradle": true, "dist": true,
	}
	seenRoots := map[string]bool{}
	_ = filepath.WalkDir(m.Root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if skipDirs[name] {
				return filepath.SkipDir
			}
			// A "java" directory whose parent is "main" is a source root.
			if name == "java" && filepath.Base(filepath.Dir(path)) == "main" {
				if !seenRoots[path] {
					seenRoots[path] = true
					m.SourceRoots = append(m.SourceRoots, path)
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".java") {
			return nil
		}
		sf := SourceFile{Path: path, Name: strings.TrimSuffix(filepath.Base(path), ".java")}
		if data, err := os.ReadFile(path); err == nil {
			if mm := pkgRe.FindSubmatch(data); mm != nil {
				sf.Pkg = string(mm[1])
			}
			if mainMethodRe.Match(data) {
				sf.HasMain = true
			}
		}
		if sf.Pkg != "" {
			sf.FQN = sf.Pkg + "." + sf.Name
		} else {
			sf.FQN = sf.Name
		}
		m.Sources = append(m.Sources, sf)
		return nil
	})
	sort.Slice(m.Sources, func(i, j int) bool {
		return m.Sources[i].FQN < m.Sources[j].FQN
	})
	if len(m.SourceRoots) == 0 {
		// Fall back to the conventional root source dir for -sourcepath.
		m.SourceRoots = []string{m.SrcDir}
	}
}

// detectMainClass chooses a main class: prefer pom <mainClass>, otherwise a
// discovered source containing a main method.
func (m *Maven) detectMainClass() {
	if m.MainClass != "" {
		return
	}
	for _, s := range m.Sources {
		if s.HasMain {
			m.MainClass = s.FQN
			return
		}
	}
}

// MainCandidates returns source files that declare a main method.
func (m *Maven) MainCandidates() []SourceFile {
	var out []SourceFile
	for _, s := range m.Sources {
		if s.HasMain {
			out = append(out, s)
		}
	}
	return out
}

// Classpath computes the full runtime classpath (every module's target/classes
// + dependencies) by invoking Maven's dependency plugin. For multi-module
// projects all target/classes directories are included.
func (m *Maven) Classpath() (string, error) {
	if _, err := os.Stat(m.ClassesDir); err != nil {
		return "", errors.New("project is not compiled; run Build() first")
	}
	deps, err := m.dependencyClasspath()
	if err != nil {
		return "", err
	}
	parts := m.moduleClassesDirs()
	for _, p := range filepath.SplitList(deps) {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, string(os.PathListSeparator)), nil
}

func (m *Maven) dependencyClasspath() (string, error) {
	out, err := exec.Command("mvn", "-q",
		"-Dmdep.outputFile="+os.DevNull,
		"dependency:build-classpath").CombinedOutput()
	_ = out
	// Build-classpath prints to stdout when using the inline form below; we use a
	// dedicated temp file to avoid mixing with Maven noise.
	tmp, err := os.CreateTemp("", "gojava-cp-*.txt")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)

	cmd := exec.Command("mvn", "-q", "-Dmdep.outputFile="+tmpPath, "dependency:build-classpath")
	cmd.Dir = m.Root
	if combined, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("mvn dependency:build-classpath failed: %w\n%s", err, combined)
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// Build compiles the project using Maven (mvn -q compile).
func (m *Maven) Build() error {
	cmd := exec.Command("mvn", "-q", "compile")
	cmd.Dir = m.Root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("mvn compile failed: %w\n%s", err, out)
	}
	return nil
}

// IsCompiled reports whether the project's compiled output (target/classes)
// already exists, i.e. a prior build has produced class files that jdb can
// launch against without recompiling.
func (m *Maven) IsCompiled() bool {
	if m.ClassesDir == "" {
		return false
	}
	if _, err := os.Stat(m.ClassesDir); err == nil {
		return true
	}
	return false
}

// SourcePath returns the path(s) to pass to jdb's -sourcepath option. For
// multi-module projects this includes every src/main/java directory found.
func (m *Maven) SourcePath() string {
	if len(m.SourceRoots) > 0 {
		return strings.Join(m.SourceRoots, string(os.PathListSeparator))
	}
	return m.SrcDir
}

// moduleClassesDirs scans the tree (shallow under each module) for compiled
// target/classes directories, supporting multi-module projects.
func (m *Maven) moduleClassesDirs() []string {
	var dirs []string
	seen := map[string]bool{}
	_ = filepath.WalkDir(m.Root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "target" {
				classes := filepath.Join(path, "classes")
				if _, err := os.Stat(classes); err == nil && !seen[classes] {
					seen[classes] = true
					dirs = append(dirs, classes)
				}
				return filepath.SkipDir // don't descend into target
			}
		}
		return nil
	})
	if len(dirs) == 0 {
		dirs = []string{m.ClassesDir}
	}
	return dirs
}

// SourceByFQN returns the source file for a fully qualified class name, if any.
func (m *Maven) SourceByFQN(fqn string) (SourceFile, bool) {
	for _, s := range m.Sources {
		if s.FQN == fqn {
			return s, true
		}
	}
	return SourceFile{}, false
}

// FindClassForLine finds the source file containing the given class name.
func (m *Maven) FindSourceByClass(class string) (SourceFile, bool) {
	// match by FQN or by simple name
	for _, s := range m.Sources {
		if s.FQN == class || s.Name == class {
			return s, true
		}
	}
	return SourceFile{}, false
}
