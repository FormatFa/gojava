package ui

import (
	"fmt"
	"strings"

	"github.com/ljhtool/gojava/internal/debug"
	"github.com/ljhtool/gojava/internal/jdb"
)

// populateSidebar fills the files and breakpoints lists from the project and the
// live session state.
func (a *App) populateSidebar() {
	a.app.QueueUpdateDraw(func() {
		a.filesList.Clear()
		if a.proj != nil {
			for _, sf := range a.proj.Sources {
				label := sf.FQN
				if sf.HasMain {
					label = "[green]" + label + " (main)[-]"
				}
				captured := sf
				a.filesList.AddItem(label, sf.Path, 0, func() {
					a.openSourceFile(captured)
				})
			}
		}
	})
}

// openDefaultFile opens the main class source (or the first source file) in the
// source view. Runs on the UI thread.
func (a *App) openDefaultFile() {
	if a.proj == nil || len(a.proj.Sources) == 0 {
		return
	}
	if a.proj.MainClass != "" {
		if sf, ok := a.proj.FindSourceByClass(a.proj.MainClass); ok {
			a.loadSource(sf.Path, sf.FQN)
			return
		}
	}
	sf := a.proj.Sources[0]
	a.loadSource(sf.Path, sf.FQN)
}

// renderBreakpointsList refreshes the breakpoints sidebar from the session state.
func (a *App) renderBreakpointsList(bps []jdb.Breakpoint) {
	a.app.QueueUpdateDraw(func() {
		a.bpList.Clear()
		if len(bps) == 0 {
			a.bpList.AddItem("(none)", "", 0, nil)
			return
		}
		for _, b := range bps {
			b := b
			label := b.String()
			a.bpList.AddItem(label, b.Spec(), 0, func() {
				a.jumpToBreakpoint(b)
			})
		}
	})
}

// renderThreadsList populates the threads panel. The current thread is
// highlighted; selecting an entry switches jdb's current thread.
func (a *App) renderThreadsList(ts []jdb.Thread) {
	a.app.QueueUpdateDraw(func() {
		a.threadsList.Clear()
		if len(ts) == 0 {
			a.threadsList.AddItem("(no threads / not attached)", "", 0, nil)
			return
		}
		curIdx := 0
		for i, t := range ts {
			t := t
			marker := "  "
			if t.Name == a.currentThread {
				marker = "▶ "
				curIdx = i
			}
			color := "white"
			switch {
			case strings.Contains(t.State, "running"):
				color = "green"
			case strings.Contains(t.State, "waiting") || strings.Contains(t.State, "sleeping"):
				color = "gray"
			case strings.Contains(t.State, "monitor"):
				color = "yellow"
			}
			label := fmt.Sprintf("%s[%s]%-28s[-] [gray]%s[-]", marker, color, t.Name, shortState(t.State))
			a.threadsList.AddItem(label, t.ID, 0, func() {
				a.switchThread(t)
			})
		}
		a.threadsList.SetCurrentItem(curIdx)
	})
}

// refreshThreads queries jdb for the thread list and re-renders the panel.
func (a *App) refreshThreads() {
	if a.session == nil {
		a.app.QueueUpdateDraw(func() {
			a.threadsList.Clear()
			a.threadsList.AddItem("(no active session)", "", 0, nil)
		})
		return
	}
	go func() {
		ts, err := a.session.ThreadsList()
		if err != nil {
			a.logConsole("[red]threads: " + err.Error())
			return
		}
		a.renderThreadsList(ts)
	}()
}

// switchThread makes the selected thread jdb's current thread and dumps its
// stack so the user can see where it is.
func (a *App) switchThread(t jdb.Thread) {
	if a.session == nil {
		return
	}
	go func() {
		out, err := a.session.SwitchThread(t.ID)
		if err != nil {
			a.logConsole("[red]thread " + t.ID + ": " + err.Error())
			return
		}
		a.logConsole(fmt.Sprintf("[green]switched to thread [yellow]%s (0x%s)", t.Name, t.ID))
		if strings.TrimSpace(out) != "" {
			a.logConsole("[gray]" + strings.TrimSpace(out))
		}
		a.app.QueueUpdateDraw(func() { a.currentThread = t.Name })
		// dump the new current thread's stack into the console for context
		if where, err := a.session.Where(); err == nil {
			for _, line := range strings.Split(strings.TrimRight(where, "\n"), "\n") {
				if line = strings.TrimRight(line, " \r"); line != "" {
					a.logConsole("[white]" + line)
				}
			}
		}
	}()
}

func shortState(s string) string {
	if len(s) > 18 {
		return s[:18]
	}
	return s
}

// renderVarsList populates the variables panel. Selecting an entry (Enter) runs
// `print <name>` to expand/inspect it.
func (a *App) renderVarsList(vars []jdb.Variable) {
	a.app.QueueUpdateDraw(func() {
		a.varsList.Clear()
		if len(vars) == 0 {
			a.varsList.AddItem("(no variables / not stopped)", "", 0, nil)
			return
		}
		for _, v := range vars {
			v := v
			nameColor := "cyan"
			if v.Kind == "arg" {
				nameColor = "yellow"
			}
			val := v.Value
			if len(val) > 60 {
				val = val[:60] + "…"
			}
			label := fmt.Sprintf("[%s]%-18s[-] = [white]%s[-]", nameColor, v.Name, val)
			a.varsList.AddItem(label, v.Name, 0, func() {
				a.inspectVar(v.Name)
			})
		}
	})
}

// refreshVars queries jdb for the current frame's locals/args and re-renders the
// variables panel.
func (a *App) refreshVars() {
	if a.session == nil {
		a.app.QueueUpdateDraw(func() {
			a.varsList.Clear()
			a.varsList.AddItem("(no active session)", "", 0, nil)
		})
		return
	}
	go func() {
		vars, err := a.session.LocalsList()
		if err != nil {
			a.logConsole("[red]locals: " + err.Error())
			return
		}
		a.renderVarsList(vars)
	}()
}

// inspectVar runs `print <name>` for the selected variable and prints the full
// value into the console (useful to expand object instances).
func (a *App) inspectVar(name string) {
	if a.session == nil {
		return
	}
	go func() {
		out, err := a.session.Print(name)
		if err != nil {
			a.logConsole("[red]print " + name + ": " + err.Error())
			return
		}
		for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
			if line = strings.TrimRight(line, " \r"); line != "" {
				a.logConsole("[white]" + line)
			}
		}
	}()
}

// jumpToBreakpoint opens the file for a breakpoint and selects its line. Runs on
// the UI thread (called from the breakpoints list selection callback).
func (a *App) jumpToBreakpoint(b jdb.Breakpoint) {
	if a.proj == nil {
		return
	}
	if b.Line > 0 {
		if sf, ok := a.proj.FindSourceByClass(b.Class); ok {
			a.loadSource(sf.Path, sf.FQN)
			if b.Line > 0 && b.Line <= len(a.loadedLines) {
				a.sourceView.Select(b.Line-1, colCode)
			}
		}
	}
}

// showBreakpoints (F4) refreshes and focuses the breakpoint list.
func (a *App) showBreakpoints() {
	if a.session == nil {
		a.logConsoleSync("[yellow]no active session")
		return
	}
	a.focusPanel(a.bpList)
	go func() {
		bps, err := a.session.Driver.ListBreakpoints()
		if err != nil {
			a.logConsole("[red]" + err.Error())
			return
		}
		a.renderBreakpointsList(bps)
		a.refreshStatus()
	}()
}

// applySessionState mirrors the session state into the UI (markers, lists,
// status) whenever a state update arrives.
func (a *App) applySessionState(st debug.State) {
	bps := st.Breakpoints
	stopped := st.Current
	// Rebuild the fileBPs map on the UI thread (renderSource reads it there).
	a.app.QueueUpdateDraw(func() {
		a.fileBPs = make(map[string]map[int]bool)
		for _, b := range bps {
			if b.Line <= 0 || a.proj == nil {
				continue
			}
			if sf, ok := a.proj.FindSourceByClass(b.Class); ok {
				path := sf.Path
				if a.fileBPs[path] == nil {
					a.fileBPs[path] = make(map[int]bool)
				}
				a.fileBPs[path][b.Line] = true
			}
		}
		if stopped != nil {
			a.currentThread = stopped.Thread
		}
	})
	a.markCurrent(stopped)
	a.renderBreakpointsList(st.Breakpoints)
	if stopped != nil {
		a.refreshThreads()
		a.refreshVars()
	}
	a.refreshStatus()
}
