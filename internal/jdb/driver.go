// Package jdb wraps the JDK's jdb command-line debugger as a controllable
// subprocess. The driver owns a single reader goroutine that continuously
// consumes jdb's stdout, parses structured events (breakpoint hits, VM
// start/death) and pairs commands with their responses through an idle/busy
// state machine.
package jdb

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// debugLog is enabled when GOJAVA_DEBUG is set; writes to stderr.
var debugLog *log.Logger

func init() {
	if os.Getenv("GOJAVA_DEBUG") != "" {
		debugLog = log.New(os.Stderr, "[jdb] ", log.Lmicroseconds)
	}
}

func dbg(format string, args ...any) {
	if debugLog != nil {
		debugLog.Printf(format, args...)
	}
}

// EventType describes the kind of asynchronous event produced by jdb.
type EventType int

const (
	EventVMStart EventType = iota // the debuggee VM has started
	EventStopped                  // execution stopped (breakpoint hit / step / exception)
	EventVMDeath                  // the debuggee VM has terminated
	EventOutput                   // generic informational output line
)

// Event is a parsed jdb occurrence delivered to the application.
type Event struct {
	Type EventType
	Text string
	// Stop is populated for EventStopped and holds the parsed current location.
	Stop *StopLocation
}

// StopLocation describes where the VM is currently suspended.
type StopLocation struct {
	Thread string
	Class  string
	Method string
	Line   int
}

// Status is the high level state of the driver.
type Status int

const (
	StatusStarting Status = iota
	StatusRunning   // jdb ready; debuggee may be running or suspended
	StatusSuspended // stopped at a breakpoint/step
	StatusDead      // the jdb process / debuggee has exited
)

func (s Status) String() string {
	switch s {
	case StatusStarting:
		return "starting"
	case StatusRunning:
		return "running"
	case StatusSuspended:
		return "suspended"
	case StatusDead:
		return "exited"
	default:
		return "unknown"
	}
}

// StopMatch patterns match jdb "stopped" announcements. jdb is localized so we
// match both English and the common translated forms (defensive; the driver
// forces the English locale via JAVA_TOOL_OPTIONS).
var stopPatterns = []*regexp.Regexp{
	regexp.MustCompile(`Breakpoint hit:\s*"thread=(?P<t>[^"]+)",\s*(?P<c>[\w.$]+)\.(?P<m>[\w$<>]+)\(\),\s*line=(?P<l>\d+)`),
	regexp.MustCompile(`Step completed:\s*"thread=(?P<t>[^"]+)",\s*(?P<c>[\w.$]+)\.(?P<m>[\w$<>]+)\(\),\s*line=(?P<l>\d+)`),
	regexp.MustCompile(`Exception occurred:\s*"thread=(?P<t>[^"]+)",\s*(?P<c>[\w.$]+)\.(?P<m>[\w$<>]+)\(\),\s*line=(?P<l>\d+)`),
	regexp.MustCompile(`断点命中.*"thread=(?P<t>[^"]+)".*,\s*(?P<c>[\w.$]+)\.(?P<m>[\w$<>]+)\([^)]*\).*?(?:line=|行=)?(?P<l>\d+)`),
	regexp.MustCompile(`单步完成.*"thread=(?P<t>[^"]+)".*,\s*(?P<c>[\w.$]+)\.(?P<m>[\w$<>]+)\([^)]*\).*?(?:line=|行=)?(?P<l>\d+)`),
}

var deathMarkers = []string{
	"The application exited",
	"The application has exited",
	"VM exiting",
	"应用程序已退出",
	"VM 已退出",
}

var startMarkers = []string{
	"VM Started",
	"VM 已启动",
}

// Driver controls a single jdb session.
type Driver struct {
	mu    sync.Mutex
	cond  *sync.Cond
	state driverState
	dead  bool

	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser

	status Status

	// collected accumulates the response text of the command currently in flight.
	collected *strings.Builder

	responseCh chan string
	events     chan Event
	done       chan struct{}

	started   bool
	quitOnce  sync.Once
}

type driverState int

const (
	stIdle driverState = iota // jdb is at its prompt, awaiting a command
	stBusy                    // a command has been sent; awaiting its response prompt
)

// New creates a driver that is not yet started.
func New() *Driver {
	d := &Driver{
		state:      stIdle,
		events:     make(chan Event, 128),
		responseCh: make(chan string, 1),
		done:       make(chan struct{}),
		collected:  &strings.Builder{},
	}
	d.cond = sync.NewCond(&d.mu)
	return d
}

// Events returns the channel of parsed jdb events.
func (d *Driver) Events() <-chan Event { return d.events }

// Status reports the current driver status.
func (d *Driver) Status() Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.status
}

// Done returns a channel closed when the underlying jdb process has exited.
func (d *Driver) Done() <-chan struct{} { return d.done }

// Start launches jdb with the supplied arguments. `ready` is signalled once jdb
// has printed its first prompt (it initialised and is ready for commands).
func (d *Driver) Start(args []string, ready chan<- struct{}) error {
	d.mu.Lock()
	if d.started {
		d.mu.Unlock()
		return errors.New("jdb driver already started")
	}
	d.started = true
	d.status = StatusStarting
	d.mu.Unlock()

	cmd := exec.Command("jdb", args...)
	cmd.Env = englishLocaleEnv()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("jdb stdin pipe: %w", err)
	}
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	d.mu.Lock()
	d.cmd = cmd
	d.stdin = stdin
	d.stdout = pr
	d.mu.Unlock()

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start jdb: %w", err)
	}

	go d.readLoop(ready)
	go d.wait(pw)
	return nil
}

func (d *Driver) wait(pw io.WriteCloser) {
	err := d.cmd.Wait()
	if pw != nil {
		pw.Close()
	}
	d.mu.Lock()
	d.dead = true
	d.status = StatusDead
	d.cond.Broadcast()
	d.mu.Unlock()
	select {
	case d.events <- Event{Type: EventVMDeath, Text: fmt.Sprintf("jdb exited: %v", err)}:
	default:
	}
	close(d.done)
}

// readLoop continuously consumes jdb output via a feeder goroutine, emitting
// events and driving the idle/busy state machine. Because jdb's prompt thread
// and its VM-event thread both write to stdout (so the prompt may be glued to
// following output), a prompt is only confirmed after a short idle window.
func (d *Driver) readLoop(firstReady chan<- struct{}) {
	firstSignalled := false

	chunks := make(chan []byte, 16)
	go func() {
		tmp := make([]byte, 4096)
		for {
			n, err := d.stdout.Read(tmp)
			if n > 0 {
				dup := make([]byte, n)
				copy(dup, tmp[:n])
				select {
				case chunks <- dup:
				case <-d.done:
					return
				}
			}
			if err != nil {
				close(chunks)
				return
			}
		}
	}()

	const idle = 60 * time.Millisecond
	var buf []byte
	var quiet <-chan time.Time

	for {
		if quiet == nil {
			quiet = time.After(idle)
		}
		select {
		case chunk, ok := <-chunks:
			quiet = nil
			if !ok {
				if len(buf) > 0 {
					d.handleLine(string(buf), &firstSignalled, firstReady)
				}
				return
			}
			buf = append(buf, chunk...)
			buf = d.processLines(buf, &firstSignalled, firstReady)
		case <-quiet:
			quiet = nil
			// If the trailing remainder begins with a prompt, confirm it. The
			// remainder may be a bare prompt or a prompt glued to partial
			// content (kept for the next line).
			s := strings.TrimRight(string(buf), "\r")
			if _, rest, ok := splitPrompt(s); ok {
				d.onPrompt(&firstSignalled, firstReady)
				if strings.TrimSpace(rest) == "" {
					buf = nil
				} else {
					buf = []byte(rest)
				}
			}
		}
	}
}

// promptPrefixRe matches a jdb prompt at the start of text: either the default
// "> " prompt or a thread frame prompt like "main[1] ".
var promptPrefixRe = regexp.MustCompile(`^(> ?|[^\[\]\n]+\[\d+\] )`)

// splitPrompt reports whether text begins with a jdb prompt, returning the
// prompt and the remaining text.
func splitPrompt(text string) (string, string, bool) {
	loc := promptPrefixRe.FindStringIndex(text)
	if loc == nil {
		return "", text, false
	}
	return text[:loc[1]], text[loc[1]:], true
}

// processLines handles complete (newline-terminated) lines in buf and returns
// the trailing remainder. A prompt embedded at a line start is handled within
// handleLine; a trailing prompt-only remainder is confirmed by readLoop's idle
// window.
func (d *Driver) processLines(buf []byte, firstSignalled *bool, firstReady chan<- struct{}) []byte {
	for {
		idx := bytes.IndexByte(buf, '\n')
		if idx < 0 {
			break
		}
		line := buf[:idx]
		buf = buf[idx+1:]
		d.handleLine(string(line), firstSignalled, firstReady)
	}
	return buf
}

func (d *Driver) handleLine(raw string, firstSignalled *bool, firstReady chan<- struct{}) {
	text := strings.TrimRight(raw, "\r")

	// A line may begin with a prompt glued to forwarded content (e.g.
	// "main[1] 7  for (...) {") because jdb's prompt thread and event thread
	// interleave on stdout. Strip a leading prompt cosmetically; we do NOT fire
	// onPrompt here — readiness is confirmed only by the idle window in readLoop
	// once jdb actually goes quiet.
	if _, rest, ok := splitPrompt(text); ok {
		text = strings.TrimSpace(rest)
	}
	if strings.TrimSpace(text) == "" {
		return
	}

	// Forward as output and accumulate into the active response.
	d.emit(Event{Type: EventOutput, Text: text})
	d.mu.Lock()
	busy := d.state == stBusy
	if busy && d.collected != nil {
		fmt.Fprintln(d.collected, text)
	}
	d.mu.Unlock()

	switch {
	case matchAny(text, startMarkers):
		d.mu.Lock()
		d.status = StatusRunning
		d.mu.Unlock()
		d.emit(Event{Type: EventVMStart, Text: text})
	case matchAny(text, deathMarkers):
		d.mu.Lock()
		d.status = StatusDead
		d.mu.Unlock()
		d.emit(Event{Type: EventVMDeath, Text: text})
	default:
		if loc := parseStop(text); loc != nil {
			d.mu.Lock()
			d.status = StatusSuspended
			d.mu.Unlock()
			d.emit(Event{Type: EventStopped, Text: text, Stop: loc})
		}
	}
}

// onPrompt is called whenever a jdb prompt is observed. If a command is in
// flight (busy), the collected text is delivered as its response and the driver
// returns to idle; otherwise the prompt is an unsolicited idle re-prompt.
func (d *Driver) onPrompt(firstSignalled *bool, firstReady chan<- struct{}) {
	dbg("PROMPT detected (state before=%d)", d.state)
	if !*firstSignalled {
		*firstSignalled = true
		if firstReady != nil {
			close(firstReady)
		}
	}
	d.mu.Lock()
	if d.state == stBusy {
		resp := d.collected.String()
		dbg("PROMPT -> delivering response (%d bytes), state idle", len(resp))
		d.collected.Reset()
		d.state = stIdle
		d.cond.Broadcast()
		d.mu.Unlock()
		select {
		case d.responseCh <- resp:
		default:
		}
	} else {
		dbg("PROMPT -> unsolicited (idle), reset")
		if d.collected != nil {
			d.collected.Reset()
		}
		d.mu.Unlock()
	}
}

func (d *Driver) emit(ev Event) {
	select {
	case d.events <- ev:
	default:
	}
}

// Exec sends a command to jdb and blocks until jdb's next prompt, returning the
// output produced in between. It must not be called from the UI goroutine for
// long-running commands (cont/step) — run those in a goroutine.
func (d *Driver) Exec(command string) (string, error) {
	dbg("EXEC %q (waiting for idle)", command)
	d.mu.Lock()
	for d.state == stBusy {
		d.cond.Wait()
	}
	if d.dead {
		d.mu.Unlock()
		return "", errors.New("jdb is not running")
	}
	d.state = stBusy
	dbg("EXEC %q -> busy, sending", command)
	if d.collected != nil {
		d.collected.Reset()
	} else {
		d.collected = &strings.Builder{}
	}
	_, err := io.WriteString(d.stdin, command+"\n")
	if err != nil {
		d.state = stIdle
		d.cond.Broadcast()
		d.mu.Unlock()
		return "", fmt.Errorf("write command: %w", err)
	}
	stdin := d.stdin
	d.mu.Unlock()

	// Drain any buffered response first.
	select {
	case resp := <-d.responseCh:
		dbg("EXEC %q -> returned %d bytes: %q", command, len(resp), resp)
		return resp, nil
	case <-d.done:
		_ = stdin
		return "", errors.New("jdb exited while waiting for response")
	}
}

// Quit sends the quit command and waits for the process to exit.
func (d *Driver) Quit() {
	d.quitOnce.Do(func() {
		d.mu.Lock()
		stdin := d.stdin
		dead := d.dead
		d.mu.Unlock()
		if dead || stdin == nil {
			return
		}
		_, _ = io.WriteString(stdin, "quit\n")
	})
}

// englishLocaleEnv returns os.Environ with JAVA_TOOL_OPTIONS forced to request
// the English locale so jdb's messages are deterministic for parsing.
func englishLocaleEnv() []string {
	const marker = "JAVA_TOOL_OPTIONS="
	desired := marker + "-Duser.language=en -Duser.country=US"
	env := os.Environ()
	out := make([]string, 0, len(env)+1)
	seen := false
	for _, e := range env {
		if strings.HasPrefix(e, marker) {
			out = append(out, desired)
			seen = true
		} else {
			out = append(out, e)
		}
	}
	if !seen {
		out = append(out, desired)
	}
	return out
}

func matchAny(s string, markers []string) bool {
	for _, m := range markers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func parseStop(line string) *StopLocation {
	for _, re := range stopPatterns {
		if m := re.FindStringSubmatch(line); m != nil {
			loc := &StopLocation{}
			for i, name := range re.SubexpNames() {
				switch name {
				case "t":
					loc.Thread = m[i]
				case "c":
					loc.Class = m[i]
				case "m":
					loc.Method = m[i]
				case "l":
					fmt.Sscanf(m[i], "%d", &loc.Line)
				}
			}
			if loc.Class != "" && loc.Line > 0 {
				return loc
			}
		}
	}
	return nil
}
