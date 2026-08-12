// Package debug orchestrates a debugging session on top of the jdb driver and a
// loaded project. It launches or attaches jdb, forwards events and keeps a
// local mirror of the breakpoint set so the UI can render it synchronously.
package debug

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"

	"github.com/ljhtool/gojava/internal/jdb"
	"github.com/ljhtool/gojava/internal/project"
)

// errNotReady is returned by Session methods when the underlying jdb driver has
// not been created yet (Start has not completed) or has already gone away. This
// keeps callers from panicking on a nil Driver during the window between
// Session construction / assignment to the UI and Start finishing.
var errNotReady = errors.New("jdb session is not ready yet")

// Mode selects how the debuggee VM is connected to.
type Mode int

const (
	ModeLaunch Mode = iota // jdb launches the application
	ModeAttach             // attach to an already running VM
)

// State is the current high-level session state, mirrored from jdb events.
type State struct {
	Status      jdb.Status
	Current     *jdb.StopLocation
	Breakpoints []jdb.Breakpoint
}

// Session owns a jdb driver and the project context for a debugging session.
type Session struct {
	mu   sync.Mutex
	Mode Mode
	Proj *project.Maven

	Driver *jdb.Driver
	state  State

	// Host/Port for attach mode; MainClass for launch mode.
	Host      string
	Port      string
	MainClass string

	// OnState is invoked (from the event goroutine) whenever state changes so
	// the UI can refresh.
	OnState func(State)

	// OnEvent is invoked for every raw jdb event (output logging etc.).
	OnEvent func(jdb.Event)

	started bool
}

// NewSession creates a session over the given project (launch mode).
func NewSession(proj *project.Maven) *Session {
	return &Session{Proj: proj, Mode: ModeLaunch}
}

// NewAttachSession creates a session that will attach to host:port.
func NewAttachSession(proj *project.Maven, host, port string) *Session {
	s := NewSession(proj)
	s.Mode = ModeAttach
	s.Host = host
	s.Port = port
	return s
}

// State returns a snapshot of the current session state.
func (s *Session) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Session) setState(fn func(*State)) {
	s.mu.Lock()
	fn(&s.state)
	snap := s.state
	s.mu.Unlock()
	if s.OnState != nil {
		s.OnState(snap)
	}
}

func (s *Session) emit(ev jdb.Event) {
	if s.OnEvent != nil {
		s.OnEvent(ev)
	}
	switch ev.Type {
	case jdb.EventVMStart:
		s.setState(func(st *State) { st.Status = jdb.StatusRunning })
	case jdb.EventStopped:
		s.setState(func(st *State) {
			st.Status = jdb.StatusSuspended
			st.Current = ev.Stop
		})
	case jdb.EventVMDeath:
		s.setState(func(st *State) {
			st.Status = jdb.StatusDead
			st.Current = nil
		})
	default:
		// Plain output: already forwarded via OnEvent for the console; no state
		// change and therefore no UI redraw here.
	}
}

// Start launches jdb and begins forwarding events.
func (s *Session) Start() error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return fmt.Errorf("session already started")
	}
	s.started = true
	s.mu.Unlock()

	s.Driver = jdb.New()
	args, err := s.buildArgs()
	if err != nil {
		return err
	}

	ready := make(chan struct{})
	if err := s.Driver.Start(args, ready); err != nil {
		return err
	}

	// Pump events.
	go func() {
		for {
			select {
			case ev, ok := <-s.Driver.Events():
				if !ok {
					return
				}
				s.emit(ev)
			case <-s.Driver.Done():
				return
			}
		}
	}()

	// Wait for jdb to be ready.
	select {
	case <-ready:
	case <-s.Driver.Done():
		return fmt.Errorf("jdb exited before becoming ready")
	}
	s.setState(func(st *State) { st.Status = jdb.StatusRunning })

	// Refresh the breakpoint mirror now that we're ready.
	go s.RefreshBreakpoints()
	return nil
}

func (s *Session) buildArgs() ([]string, error) {
	var args []string
	srcPath := "."
	if s.Proj != nil {
		srcPath = s.Proj.SourcePath()
		args = append(args, "-sourcepath", srcPath)
	}
	switch s.Mode {
	case ModeLaunch:
		if s.Proj == nil {
			return nil, fmt.Errorf("launch mode requires a project")
		}
		main := s.MainClass
		if main == "" {
			main = s.Proj.MainClass
		}
		if main == "" {
			return nil, fmt.Errorf("no main class detected; set one before launching")
		}
		cp, err := s.Proj.Classpath()
		if err != nil {
			return nil, err
		}
		args = append(args, "-classpath", cp, main)
	case ModeAttach:
		host := s.Host
		if host == "" {
			host = "localhost"
		}
		// Use the explicit SocketAttach connector so socket transport is used on
		// every platform (a bare "-attach host:port" defaults to shared-memory
		// transport on Windows and fails).
		args = append(args, "-connect",
			"com.sun.jdi.SocketAttach:hostname="+host+",port="+s.Port)
	}
	return args, nil
}

// Run begins execution (launch mode only). After Start the VM is suspended; Run
// issues the jdb `run` command.
func (s *Session) Run() (string, error) {
	if s.Driver == nil {
		return "", errNotReady
	}
	if s.Mode != ModeLaunch {
		return s.Driver.Cont()
	}
	return s.Driver.Exec("run")
}

// Stop sets breakpoints synchronously; keeps mirror in sync best-effort.
func (s *Session) StopAt(class string, line int) (jdb.Breakpoint, error) {
	if s.Driver == nil {
		return jdb.Breakpoint{}, errNotReady
	}
	out, err := s.Driver.StopAt(class, line)
	if err != nil {
		return jdb.Breakpoint{}, err
	}
	_ = out
	bp := jdb.Breakpoint{Class: class, Line: line}
	s.setState(func(st *State) {
		st.Breakpoints = append(st.Breakpoints, bp)
	})
	return bp, nil
}

// RemoveBreakpoint clears a breakpoint by spec.
func (s *Session) RemoveBreakpoint(spec string) error {
	if s.Driver == nil {
		return errNotReady
	}
	if _, err := s.Driver.Clear(spec); err != nil {
		return err
	}
	s.setState(func(st *State) {
		var keep []jdb.Breakpoint
		for _, b := range st.Breakpoints {
			if b.Spec() != spec {
				keep = append(keep, b)
			}
		}
		st.Breakpoints = keep
	})
	return nil
}

// RefreshBreakpoints queries jdb for the current breakpoint set and updates the
// mirror.
func (s *Session) RefreshBreakpoints() {
	if s.Driver == nil {
		return
	}
	bps, err := s.Driver.ListBreakpoints()
	if err != nil {
		return
	}
	s.setState(func(st *State) { st.Breakpoints = bps })
}

// Cont resumes execution. Runs in the caller goroutine and blocks until the
// next stop/death — callers should invoke from a goroutine.
func (s *Session) Cont() (string, error) {
	if s.Driver == nil {
		return "", errNotReady
	}
	return s.Driver.Cont()
}
func (s *Session) Step() (string, error) {
	if s.Driver == nil {
		return "", errNotReady
	}
	return s.Driver.Step()
}
func (s *Session) Next() (string, error) {
	if s.Driver == nil {
		return "", errNotReady
	}
	return s.Driver.Next()
}
func (s *Session) StepUp() (string, error) {
	if s.Driver == nil {
		return "", errNotReady
	}
	return s.Driver.StepUp()
}
func (s *Session) Locals() (string, error) {
	if s.Driver == nil {
		return "", errNotReady
	}
	return s.Driver.Locals()
}
func (s *Session) Where() (string, error) {
	if s.Driver == nil {
		return "", errNotReady
	}
	return s.Driver.Where()
}
func (s *Session) List() (string, error) {
	if s.Driver == nil {
		return "", errNotReady
	}
	return s.Driver.List()
}

// Exec forwards an arbitrary command to jdb.
func (s *Session) Exec(cmd string) (string, error) {
	if s.Driver == nil {
		return "", errNotReady
	}
	return s.Driver.Exec(cmd)
}

// ThreadsList returns all threads.
func (s *Session) ThreadsList() ([]jdb.Thread, error) {
	if s.Driver == nil {
		return nil, errNotReady
	}
	return s.Driver.ThreadsList()
}

// SwitchThread selects a thread as the current thread.
func (s *Session) SwitchThread(id string) (string, error) {
	if s.Driver == nil {
		return "", errNotReady
	}
	return s.Driver.SwitchThread(id)
}

// LocalsList returns the current frame's local variables and arguments.
func (s *Session) LocalsList() ([]jdb.Variable, error) {
	if s.Driver == nil {
		return nil, errNotReady
	}
	return s.Driver.LocalsList()
}

// Print evaluates an expression.
func (s *Session) Print(expr string) (string, error) {
	if s.Driver == nil {
		return "", errNotReady
	}
	return s.Driver.Print(expr)
}

// Stop ends the session.
func (s *Session) Stop() {
	if s.Driver != nil {
		s.Driver.Quit()
	}
}

// CurrentSourceFile resolves the file for the current stop location, if known.
func (s *Session) CurrentSourceFile() (string, int, bool) {
	s.mu.Lock()
	loc := s.state.Current
	s.mu.Unlock()
	if loc == nil || s.Proj == nil {
		return "", 0, false
	}
	if sf, ok := s.Proj.FindSourceByClass(loc.Class); ok {
		return sf.Path, loc.Line, true
	}
	// fall back to a guessed path under src/main/java
	rel := filepath.FromSlash(loc.Class) + ".java"
	return filepath.Join(s.Proj.SrcDir, rel), loc.Line, true
}
