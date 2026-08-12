// Command gojava is a terminal UI for launching and debugging Java Maven
// projects with jdb. See the README for usage.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ljhtool/gojava/internal/ui"
)

const help = `gojava — a TUI debugger for Java Maven projects (jdb powered)

Usage:
  gojava                      start the interactive UI
  gojava -project <dir>       open a project directory on startup
  gojava -attach host:port    attach to a running debuggable VM on startup

In the UI:
  (start page)  select a recent project / Ctrl+R anytime
  F2   open a project directory        F3   attach to a running VM
  F4   refresh & list breakpoints      F5   run / continue
  F6   step over   F7 step into   F8 step out
  F9   toggle breakpoint at cursor     F10  quit
  Tab  cycle focus between panels
`

func main() {
	var (
		projectDir = flag.String("project", "", "open this project directory on startup")
		attach     = flag.String("attach", "", "attach to host:port on startup")
		showHelp   = flag.Bool("h", false, "show help")
	)
	flag.Usage = func() { fmt.Fprint(os.Stdout, help) }
	flag.Parse()

	if *showHelp {
		fmt.Fprint(os.Stdout, help)
		return
	}

	app := ui.New()
	if *projectDir != "" || *attach != "" {
		app.Startup(*projectDir, *attach)
	}
	if err := app.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "gojava:", err)
		os.Exit(1)
	}
}
