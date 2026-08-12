# gojava

A terminal UI (TUI) debugger for **Java Maven** projects, built in Go and
powered by the JDK's `jdb`. Open a project directory, set breakpoints on source
lines, run or attach, then step/continue while watching the live jdb session —
all from the terminal.

## Features

- **Recent projects start page** — opens with your last projects (up to 10);
  pick one to resume, or browse for a new one.
- **Open a Maven project** by browsing to its directory (detected via `pom.xml`).
- **Launch** the project: compiles with `mvn compile`, computes the classpath,
  detects the main class, and starts `jdb` in launch mode (suspended).
- **Attach** to an already-running debuggable VM (`-agentlib:jdwp=...`) over a
  socket.
- **Source viewer** with line numbers, breakpoint markers (`●`) and the current
  execution line (`▶`).
- **Toggle breakpoints** on any source line.
- **Breakpoints panel** listing all set breakpoints (jump-to on select).
- **Step / continue / step-out / step-into** hotkeys.
- **Live jdb console** with a command input for arbitrary jdb commands
  (`locals`, `where`, `print expr`, `threads`, …).
- A robust jdb driver that copes with jdb's non-newline-terminated prompts,
  thread-scoped prompts (`main[1]`), localized output, and stdout interleaving
  between jdb's prompt thread and the VM-event thread.

## Requirements

- Go 1.21+
- A JDK with `java` and **`jdb`** on `PATH`
- Apache **Maven** on `PATH` (for launch mode: compile + classpath)

## Build

```bash
go build -o gojava .
```

## Usage

```bash
./gojava                           # start page: pick a recent project or browse
./gojava -project ./my-maven-app   # open a project on startup
./gojava -attach localhost:5005    # attach to a running VM on startup
```

The list of recent projects is persisted to
`~/Library/Application Support/gojava/recents.json` (or
`~/.config/gojava/recents.json` on Linux; override with `GOJAVA_CONFIG_DIR`).

To attach, start your app with the debug agent first, e.g.:

```bash
java -agentlib:jdwp=transport=dt_socket,server=y,suspend=y,address=*:5005 \
     -cp target/classes com.example.Main
```

### Key bindings

| Key  | Action                         |
|------|--------------------------------|
| `?`  | Show / hide the keybinding help |
| `F2` | Open a project directory       |
| `Ctrl+R` | Recent projects (start page) |
| `Ctrl+P` | Find / open a file (fuzzy) |
| `F3` | Attach to a running VM         |
| `F4` | Refresh & list breakpoints     |
| `F5` | Run (launch) / Continue        |
| `F6` | Step over                      |
| `F7` | Step into                      |
| `F8` | Step out                       |
| `F9` | Toggle breakpoint at cursor    |
| `F10`| Quit                           |
| `Tab`/`Shift+Tab` | Cycle focus through all panels |
| `1`/`2`/`3`/`4` | Focus Sources / Breakpoints / Threads / Variables panel |
| `r` (threads/vars) | Refresh the thread / variable list |
| `Enter` (source) | Toggle breakpoint on the selected line |
| `Enter` (files)  | Open the file in the source view         |
| `Enter` (threads) | Switch to the selected thread (`thread <id>`) |
| `Enter` (variables) | Inspect a variable (`print <name>`, full value in console) |

In the directory browser: `Enter` to descend, `o` to select the current
directory as the project, `U`/`-` to go up, `Esc` to cancel.

## Layout

All panels are visible at the same time (no tab switching):

```
┌─ gojava · project · status · current location ────────────────────────────┐
├─ Project ──────┬─ Source ──────────────────────────┬─ Debug ───────────────┤
│ Sources (1)    │  ●  12    for (int i = 0; i < n; i++) {                  │
│  com.ex.Main   │  ▶  13        total += items[i];                         │
│ Breakpoints(2) │     14    }                                                    │
│  Main:13       │                                                                │
│                ├────────────────────────────────┬─ Threads (3) ─────────────┤
│                │                                │ ▶ main            running │
│                │                                │   Reference Handler       │
│                │                                │  Variables (4)            │
│                │                                │   i = 2                   │
│                │                                │   total = 3               │
├────────────────┴─ jdb output ───────────────────┴───────────────────────────┤
│ > stop at com.example.Main:13                                               │
│ Breakpoint hit: "thread=main", com.example.Main.main(), line=13 ...         │
├─────────────────────────────────────────────────────────────────────────────┤
│ jdb> _                                                                      │
└─────────────────────────────────────────────────────────────────────────────┘
```

## Architecture

```
main.go                  entry point + CLI flags
internal/
  jdb/
    driver.go            jdb subprocess driver (idle/busy state machine,
                         quiet-window prompt detection, event parsing)
    commands.go          high-level jdb commands + breakpoint parsing
  project/
    maven.go             pom.xml parsing, source discovery, main-class
                         detection, classpath computation, build
  recents/
    recents.go           recent-projects store (JSON, max 10)
  debug/
    session.go           orchestrates a session over jdb + project,
                         launch vs attach, event/state forwarding
  ui/
    app.go               layout, status bar, global hotkeys, focus
    recents.go           "Recent Projects" start page
    source.go            source table with breakpoint/execution markers
    sidebar.go           files list + breakpoints list
    browser.go           directory browser modal
    dialogs.go           open/attach/modals + command dispatch
```

### How the jdb driver works

`jdb` is driven as a subprocess. Its output is non-trivial to parse:

- The prompt is **not newline-terminated** and is sometimes **glued** to the
  following output (e.g. `> hello from demo`).
- The prompt changes to a **thread frame** form (`main[1] `) when suspended.
- jdb's prompt thread and its VM-event thread **interleave** writes on stdout.
- Output is **localized** on some systems (e.g. Chinese Windows emits GBK).

The driver handles all of this by:

1. Forcing the **English locale** via `JAVA_TOOL_OPTIONS` for deterministic
   parsing.
2. Reading stdout in chunks through a feeder goroutine.
3. Confirming a prompt only after a **short idle window** (~60 ms of silence),
   so a glued/interleaved prompt is not mistaken for a ready signal.
4. Driving an **idle/busy state machine**: `Exec` waits for idle, sends one
   command, and the next confirmed prompt delivers that command's response.
5. Recognising thread-frame prompts (`name[n] `) in addition to `>`.

Events (`VMStarted`, `Stopped` with class/method/line, `VMDeath`, and raw
output) are forwarded on a channel for the UI to react to asynchronously.

## Testing

End-to-end integration tests drive `jdb` against a bundled sample Maven project
under `sample/`, covering both **launch** and **attach** modes:

```bash
go test ./internal/debug/ -v
```

(Requires `java`, `jdb`, and `mvn` on `PATH`. Pass `-short` to skip.)

Set `GOJAVA_DEBUG=1` for verbose driver tracing on stderr.
