package jdb

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Breakpoint describes a breakpoint known to jdb.
type Breakpoint struct {
	RawSpec string // raw jdb spec e.g. "com.example.Main:10"
	Class   string
	Method  string
	Line    int
}

// Spec returns the jdb "stop" specification string.
func (b Breakpoint) Spec() string {
	if b.Line > 0 {
		return fmt.Sprintf("%s:%d", b.Class, b.Line)
	}
	return fmt.Sprintf("%s.%s", b.Class, b.Method)
}

// String returns a friendly description.
func (b Breakpoint) String() string {
	if b.Line > 0 {
		return fmt.Sprintf("%s:%d", b.Class, b.Line)
	}
	return fmt.Sprintf("%s.%s()", b.Class, b.Method)
}

// StopAt sets a line breakpoint ("stop at").
func (d *Driver) StopAt(class string, line int) (string, error) {
	return d.Exec(fmt.Sprintf("stop at %s:%d", class, line))
}

// StopIn sets a method breakpoint ("stop in").
func (d *Driver) StopIn(class, method string) (string, error) {
	return d.Exec(fmt.Sprintf("stop in %s.%s", class, method))
}

// Clear removes a breakpoint. If spec is empty, jdb lists breakpoints.
func (d *Driver) Clear(spec string) (string, error) {
	if spec == "" {
		return d.Exec("clear")
	}
	return d.Exec("clear " + spec)
}

// Cont resumes execution.
func (d *Driver) Cont() (string, error) { return d.Exec("cont") }

// Step advances into method calls (step into).
func (d *Driver) Step() (string, error) { return d.Exec("step") }

// Next steps over the current line.
func (d *Driver) Next() (string, error) { return d.Exec("next") }

// StepUp steps out of the current method.
func (d *Driver) StepUp() (string, error) { return d.Exec("step up") }

// Locals prints the local variables of the current frame.
func (d *Driver) Locals() (string, error) { return d.Exec("locals") }

// Variable is a single local variable or method argument parsed from `locals`.
type Variable struct {
	Name  string
	Value string
	Kind  string // "arg" (method argument) or "local"
}

// LocalsList runs `locals` and parses the result.
func (d *Driver) LocalsList() ([]Variable, error) {
	out, err := d.Locals()
	if err != nil {
		return nil, err
	}
	return ParseLocals(out), nil
}

// Print evaluates an expression via `print`.
func (d *Driver) Print(expr string) (string, error) { return d.Exec("print " + expr) }

// localsLineRe matches a variable line such as "  i = 0", "sum = 0" or
// "  name = \"foo\"". Section headers like "Method arguments:" / "Local
// variables:" do not contain " = " and are skipped. Leading indentation is
// optional (some jdb builds don't indent).
var localsLineRe = regexp.MustCompile(`^\s*(\S+)\s*=\s*(.*)$`)

// identRe validates that a parsed name is a plausible Java identifier, avoiding
// false matches like "(id=536)" for un-named array arguments.
var identRe = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// ParseLocals extracts variables from raw `locals` output.
func ParseLocals(out string) []Variable {
	var vars []Variable
	kind := "local"
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			continue
		case strings.HasPrefix(trimmed, "Method arguments"):
			kind = "arg"
			continue
		case strings.HasPrefix(trimmed, "Local variables"):
			kind = "local"
			continue
		}
		m := localsLineRe.FindStringSubmatch(line)
		if m == nil || !identRe.MatchString(m[1]) {
			continue
		}
		vars = append(vars, Variable{Name: m[1], Value: strings.TrimSpace(m[2]), Kind: kind})
	}
	return vars
}

// Where prints the stack of the current thread.
func (d *Driver) Where() (string, error) { return d.Exec("where") }

// List prints the source around the current location.
func (d *Driver) List() (string, error) { return d.Exec("list") }

// Threads lists all threads.
func (d *Driver) Threads() (string, error) { return d.Exec("threads") }

// Thread describes a thread parsed from jdb's `threads` output.
type Thread struct {
	ID    string // jdb thread reference id, e.g. "0x1"
	Type  string // declared type, e.g. java.lang.Thread
	Name  string // thread name, e.g. main
	State string // thread state, e.g. running / cond. waiting
}

// ThreadsList runs `threads` and parses the result.
func (d *Driver) ThreadsList() ([]Thread, error) {
	out, err := d.Exec("threads")
	if err != nil {
		return nil, err
	}
	return ParseThreads(out), nil
}

// SwitchThread sets the current thread (`thread <id>`).
func (d *Driver) SwitchThread(id string) (string, error) {
	return d.Exec("thread " + id)
}

// threadLineRe matches a jdb thread line, e.g.
//
//	(java.lang.Thread)1                           main                running
//	(java.lang.ref.Reference$ReferenceHandler)482 Reference Handler   cond. waiting
//
// The thread id is a decimal number on modern JDKs (older builds used 0xNN).
var threadLineRe = regexp.MustCompile(`\(([^)]+)\)(0x[0-9a-fA-F]+|\d+)\s+(\S.*?)\s{2,}(\S.*)$`)

// ParseThreads extracts threads from raw `threads` output.
func ParseThreads(out string) []Thread {
	var threads []Thread
	for _, line := range strings.Split(out, "\n") {
		m := threadLineRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		threads = append(threads, Thread{
			Type:  m[1],
			ID:    m[2],
			Name:  strings.TrimSpace(m[3]),
			State: strings.TrimSpace(m[4]),
		})
	}
	return threads
}

// ListBreakpoints runs "clear" (no arg) and parses the breakpoint table.
//
// Example jdb output:
//
//	断点已设置:
//	    set breakpoint com.example.Main:10
//	    set breakpoint com.example.Main.main
//	或者英文:
//	Breakpoints set:
//	    breakpoint com.example.Main:10
func (d *Driver) ListBreakpoints() ([]Breakpoint, error) {
	out, err := d.Exec("clear")
	if err != nil {
		return nil, err
	}
	return parseBreakpoints(out), nil
}

// parseBreakpoints extracts breakpoint specs from "clear" output.
func parseBreakpoints(out string) []Breakpoint {
	var result []Breakpoint
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Each entry mentions "breakpoint".
		if !strings.Contains(line, "breakpoint") {
			continue
		}
		fields := strings.Fields(line)
		// last field is typically the spec
		spec := fields[len(fields)-1]
		bp := parseSpec(spec)
		if bp.Class != "" {
			result = append(result, bp)
		}
	}
	return result
}

func parseSpec(spec string) Breakpoint {
	bp := Breakpoint{RawSpec: spec}
	if i := strings.LastIndex(spec, ":"); i >= 0 {
		bp.Class = spec[:i]
		if n, err := strconv.Atoi(spec[i+1:]); err == nil {
			bp.Line = n
		}
	} else if strings.Count(spec, ".") > 0 {
		// method form Class.method
		idx := strings.LastIndex(spec, ".")
		bp.Class = spec[:idx]
		bp.Method = spec[idx+1:]
	} else {
		bp.Class = spec
	}
	return bp
}
