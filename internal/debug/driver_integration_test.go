package debug

import (
	"net"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ljhtool/gojava/internal/jdb"
	"github.com/ljhtool/gojava/internal/project"
)

// sampleDir resolves the path to the bundled sample Maven project.
func sampleDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot determine test source path")
	}
	// internal/debug -> up two to repo root, then sample
	return filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(file))), "sample")
}

func waitFor(t *testing.T, ev <-chan jdb.Event, pred func(jdb.Event) bool, what string) jdb.Event {
	t.Helper()
	deadline := time.NewTimer(60 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case e, ok := <-ev:
			if !ok {
				t.Fatalf("event stream closed while waiting for %s", what)
			}
			t.Logf("[event] type=%d text=%q stop=%+v", e.Type, e.Text, e.Stop)
			if pred(e) {
				return e
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// TestDriverIntegrationLaunch drives jdb against the bundled sample project in
// launch mode: set a breakpoint, run, confirm the stop, then continue to exit.
func TestDriverIntegrationLaunch(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	dir := sampleDir(t)
	proj, err := project.Load(dir)
	if err != nil {
		t.Fatalf("load project: %v", err)
	}
	if proj.MainClass != "com.example.Main" {
		t.Fatalf("unexpected main class %q", proj.MainClass)
	}
	if err := proj.Build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	cp, err := proj.Classpath()
	if err != nil {
		t.Fatalf("classpath: %v", err)
	}

	drv := jdb.New()
	ready := make(chan struct{})
	if err := drv.Start([]string{"-sourcepath", proj.SourcePath(), "-classpath", cp, proj.MainClass}, ready); err != nil {
		t.Fatalf("start: %v", err)
	}

	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		t.Fatal("jdb never became ready")
	}

	// Set a breakpoint on an executable line: line 7 (the for-loop header).
	resp, err := drv.StopAt("com.example.Main", 7)
	if err != nil {
		t.Fatalf("set breakpoint: %v", err)
	}
	t.Logf("set bp response: %q", strings.TrimSpace(resp))

	go func() {
		if out, err := drv.Exec("run"); err != nil {
			t.Logf("run: %v", err)
		} else {
			t.Logf("run output: %q", out)
		}
	}()

	stop := waitFor(t, drv.Events(), func(e jdb.Event) bool {
		return e.Type == jdb.EventStopped && e.Stop != nil && e.Stop.Line == 7
	}, "breakpoint hit at line 7")
	t.Logf("stopped: thread=%s class=%s method=%s line=%d",
		stop.Stop.Thread, stop.Stop.Class, stop.Stop.Method, stop.Stop.Line)
	if stop.Stop.Class != "com.example.Main" {
		t.Fatalf("expected stop in com.example.Main, got %s", stop.Stop.Class)
	}

	// Variables panel: list locals/args at the current frame (right after the
	// stop, before any thread switching).
	localsRaw, err := drv.Exec("locals")
	if err != nil {
		t.Fatalf("locals: %v", err)
	}
	t.Logf("locals raw: %q", localsRaw)
	vars := jdb.ParseLocals(localsRaw)
	t.Logf("locals (%d):", len(vars))
	haveSum := false
	for _, v := range vars {
		t.Logf("  [%s] %s = %s", v.Kind, v.Name, v.Value)
		if v.Name == "sum" {
			haveSum = true
		}
	}
	if !haveSum {
		t.Fatalf("expected local 'sum' in locals list")
	}

	// Threads panel: list threads and switch to a non-main thread and back.
	threads, err := drv.ThreadsList()
	if err != nil {
		t.Fatalf("threads list: %v", err)
	}
	if len(threads) == 0 {
		t.Fatalf("expected at least one thread")
	}
	t.Logf("threads (%d):", len(threads))
	haveMain := false
	for _, th := range threads {
		t.Logf("  %s %s %s", th.ID, th.Name, th.State)
		if th.Name == "main" {
			haveMain = true
		}
	}
	if !haveMain {
		t.Fatalf("main thread not present in threads list")
	}

	// Thread switching: switch to a non-main thread, then back to main.
	var mainID, otherID, otherName string
	for _, th := range threads {
		if th.Name == "main" {
			mainID = th.ID
		} else if otherID == "" {
			otherID, otherName = th.ID, th.Name
		}
	}
	if otherID != "" {
		if out, err := drv.SwitchThread(otherID); err != nil {
			t.Logf("switch to %s (%s): %v (non-fatal)", otherName, otherID, err)
		} else {
			t.Logf("switched to %s: %q", otherName, out)
		}
	}
	if mainID != "" {
		if _, err := drv.SwitchThread(mainID); err != nil {
			t.Fatalf("switch back to main: %v", err)
		}
		where, err := drv.Where()
		if err != nil {
			t.Fatalf("where after switch: %v", err)
		}
		if !strings.Contains(where, "main") {
			t.Logf("where after switching to main:\n%s", where)
		}
	}

	// List breakpoints to exercise parsing.
	clearOut, err := drv.Exec("clear")
	if err != nil {
		t.Fatalf("clear(list): %v", err)
	}
	t.Logf("clear raw output: %q", clearOut)
	bps, err := drv.ListBreakpoints()
	if err != nil {
		t.Fatalf("list breakpoints: %v", err)
	}
	t.Logf("breakpoints: %+v", bps)

	// Continue to completion.
	go func() { _, _ = drv.Cont() }()
	death := waitFor(t, drv.Events(), func(e jdb.Event) bool {
		return e.Type == jdb.EventVMDeath
	}, "VM death")
	t.Logf("VM death: %s", strings.TrimSpace(death.Text))

	<-drv.Done()
}

// TestDriverIntegrationAttach launches the sample app as a debuggable VM
// (jdwp server, suspend=y) and attaches jdb to it, exercising the attach path.
func TestDriverIntegrationAttach(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	dir := sampleDir(t)
	proj, err := project.Load(dir)
	if err != nil {
		t.Fatalf("load project: %v", err)
	}
	if err := proj.Build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	cp, err := proj.Classpath()
	if err != nil {
		t.Fatalf("classpath: %v", err)
	}

	// Pick a free port.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().(*net.TCPAddr)
	port := addr.Port
	_ = l.Close()

	// Launch the app suspended, waiting for a debugger.
	app := exec.Command("java",
		"-agentlib:jdwp=transport=dt_socket,server=y,suspend=y,address=127.0.0.1:"+strconv.Itoa(port),
		"-cp", cp, proj.MainClass)
	app.Dir = dir
	if err := app.Start(); err != nil {
		t.Fatalf("start app: %v", err)
	}
	defer func() { _ = app.Process.Kill() }()

	// Attach jdb.
	drv := jdb.New()
	ready := make(chan struct{})
	if err := drv.Start([]string{"-sourcepath", proj.SourcePath(), "-connect",
		"com.sun.jdi.SocketAttach:hostname=127.0.0.1,port=" + strconv.Itoa(port)}, ready); err != nil {
		t.Fatalf("start jdb attach: %v", err)
	}
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		t.Fatal("jdb never became ready (attach)")
	}

	if _, err := drv.StopAt("com.example.Main", 5); err != nil {
		t.Fatalf("set breakpoint: %v", err)
	}
	go func() {
		if _, err := drv.Cont(); err != nil {
			t.Logf("cont: %v", err)
		}
	}()

	stop := waitFor(t, drv.Events(), func(e jdb.Event) bool {
		return e.Type == jdb.EventStopped && e.Stop != nil && e.Stop.Line == 5
	}, "breakpoint hit at line 5 (attach)")
	t.Logf("attach stopped: class=%s line=%d", stop.Stop.Class, stop.Stop.Line)

	go func() { _, _ = drv.Cont() }()
	waitFor(t, drv.Events(), func(e jdb.Event) bool {
		return e.Type == jdb.EventVMDeath
	}, "VM death (attach)")
	<-drv.Done()
}



