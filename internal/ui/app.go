// Package ui implements the terminal user interface for the gojava debugger
// using tview. It composes a status bar, a file/breakpoint sidebar, a source
// viewer with inline breakpoint/execution markers, a jdb output console and a
// command input field.
package ui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/ljhtool/gojava/internal/debug"
	"github.com/ljhtool/gojava/internal/project"
	"github.com/ljhtool/gojava/internal/recents"
)

// App is the root controller of the terminal UI.
type App struct {
	app   *tview.Application
	pages *tview.Pages

	proj    *project.Maven
	session *debug.Session

	// recents tracks recently opened projects for the start page.
	recents *recents.Store

	// widgets
	status      *tview.TextView
	filesList   *tview.List
	bpList      *tview.List
	threadsList *tview.List
	varsList    *tview.List
	sourceView  *tview.Table
	console     *tview.TextView
	input       *tview.InputField
	layout      *tview.Flex

	focusOrder []tview.Primitive
	focusIdx   int

	// currentThread is the name of the thread the debugger last stopped in or the
	// user switched to; used to highlight it in the threads panel.
	currentThread string

	// helpShown tracks whether the help overlay is open (used to toggle on "?").
	helpShown bool

	// current source being displayed
	currentFile   string
	currentLine   int
	currentClass  string
	loadedLines   []string
	// breakpoints per file path -> set of lines
	fileBPs map[string]map[int]bool
	// hasRun records whether the debuggee VM has been launched (launch mode).
	hasRun bool

	// startupDir / startupAttach hold optional startup actions supplied via the
	// command line; they run after the event loop starts.
	startupDir   string
	startupAttach string
}

// New constructs the application UI.
func New() *App {
	a := &App{
		app:     tview.NewApplication(),
		pages:   tview.NewPages(),
		fileBPs: make(map[string]map[int]bool),
		recents: recents.New(),
	}
	a.build()
	return a
}

// Run starts the event loop.
func (a *App) Run() error {
	// Fire any startup action once the screen is live.
	ready := make(chan struct{})
	a.app.SetBeforeDrawFunc(func(_ tcell.Screen) bool {
		select {
		case <-ready:
		default:
			close(ready)
		}
		return false
	})
	go func() {
		<-ready
		a.app.QueueUpdateDraw(func() {
			if a.startupAttach != "" {
				host, port := "localhost", "5005"
				if hp := strings.SplitN(a.startupAttach, ":", 2); len(hp) == 2 {
					host, port = hp[0], hp[1]
				}
				a.startAttach(host, port, "")
			} else if a.startupDir != "" {
				a.loadAndStartProject(a.startupDir)
			} else {
				a.showRecents()
			}
		})
	}()
	return a.app.SetRoot(a.pages, true).
		EnableMouse(true).
		SetInputCapture(a.globalInput).
		Run()
}

// Startup records optional startup actions from the command line.
func (a *App) Startup(projectDir, attach string) {
	a.startupDir = projectDir
	a.startupAttach = attach
}

// build assembles every widget and the page layout.
func (a *App) build() {
	a.status = tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignLeft)
	a.status.SetBackgroundColor(tcell.ColorDefault)
	a.status.SetText(" [::b]gojava[::-]  no project loaded  —  [yellow]?[-] help  [yellow]F2[-] open  [yellow]Ctrl+R[-] recents  [yellow]Ctrl+P[-] find  [yellow]F5[-] run  [yellow]F6[-] over  [yellow]F7[-] into  [yellow]F8[-] out  [yellow]F9[-] bp  [yellow]1-4[-] panels  [yellow]Tab[-] focus  [yellow]F10[-] quit")

	a.filesList = tview.NewList().
		ShowSecondaryText(false).
		SetMainTextColor(tcell.ColorWhite)
	a.filesList.SetBorder(true).SetTitle(" Sources (1) ").SetTitleAlign(tview.AlignLeft)

	a.bpList = tview.NewList().
		ShowSecondaryText(false).
		SetMainTextColor(tcell.ColorYellow)
	a.bpList.SetBorder(true).SetTitle(" Breakpoints (2) ").SetTitleAlign(tview.AlignLeft)

	a.threadsList = tview.NewList().
		ShowSecondaryText(false).
		SetMainTextColor(tcell.ColorWhite)
	a.threadsList.SetBorder(true).SetTitle(" Threads (3) ").SetTitleAlign(tview.AlignLeft)
	a.threadsList.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyRune && ev.Rune() == 'r' {
			a.refreshThreads()
			return nil
		}
		return ev
	})

	a.varsList = tview.NewList().
		ShowSecondaryText(false).
		SetMainTextColor(tcell.ColorWhite)
	a.varsList.SetBorder(true).SetTitle(" Variables (4) ").SetTitleAlign(tview.AlignLeft)
	a.varsList.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyRune && ev.Rune() == 'r' {
			a.refreshVars()
			return nil
		}
		return ev
	})

	// Left column: sources + breakpoints. Right column: threads + variables.
	leftCol := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.filesList, 0, 3, true).
		AddItem(a.bpList, 0, 2, false)
	leftCol.SetBorder(true).SetTitle(" ◢ Project ").SetTitleAlign(tview.AlignLeft)

	rightCol := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.threadsList, 0, 1, false).
		AddItem(a.varsList, 0, 1, false)
	rightCol.SetBorder(true).SetTitle(" ◣ Debug ").SetTitleAlign(tview.AlignLeft)

	a.sourceView = tview.NewTable().
		SetBorders(false).
		SetSelectable(true, false)
	a.sourceView.SetBorder(true).SetTitle(" Source ").SetTitleAlign(tview.AlignLeft)
	a.sourceView.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEnter {
			row, _ := a.sourceView.GetSelection()
			a.toggleBreakpointAtRow(row)
			return nil
		}
		return ev
	})

	a.console = tview.NewTextView().
		SetDynamicColors(true).
		SetScrollable(true).
		SetChangedFunc(func() { a.app.Draw() })
	a.console.SetBorder(true).SetTitle(" jdb output ").SetTitleAlign(tview.AlignLeft)

	a.input = tview.NewInputField().
		SetLabel(" [blue::b]jdb>[::-] ").
		SetLabelColor(tcell.ColorBlue).
		SetFieldBackgroundColor(tcell.ColorBlack).
		SetPlaceholder("type a jdb command (e.g. stop at com.example.Main:12) and press Enter")
	a.input.SetDoneFunc(func(key tcell.Key) {
		if key != tcell.KeyEnter {
			return
		}
		cmd := a.input.GetText()
		a.input.SetText("")
		if cmd == "" {
			return
		}
		a.logConsole("[::d]> " + cmd + "[::-]")
		a.runCommand(cmd)
	})

	mainRow := tview.NewFlex().
		AddItem(leftCol, 30, 0, false).
		AddItem(a.sourceView, 0, 1, true).
		AddItem(rightCol, 32, 0, false)

	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.status, 1, 0, false).
		AddItem(mainRow, 0, 5, true).
		AddItem(a.console, 12, 1, false).
		AddItem(a.input, 1, 0, false)

	a.layout = body
	a.pages.AddPage("main", body, true, true)

	// Focus order across all always-visible panels.
	a.focusOrder = []tview.Primitive{
		a.sourceView, a.filesList, a.bpList, a.threadsList, a.varsList, a.console, a.input,
	}
	a.focusIdx = 0
	a.app.SetFocus(a.sourceView)
	a.refreshStatusSync()
}

// cycleFocus advances focus through the panels in focusOrder.
func (a *App) cycleFocus() {
	a.focusIdx = (a.focusIdx + 1) % len(a.focusOrder)
	a.app.SetFocus(a.focusOrder[a.focusIdx])
}

// cycleFocusBack reverses focus.
func (a *App) cycleFocusBack() {
	a.focusIdx = (a.focusIdx - 1 + len(a.focusOrder)) % len(a.focusOrder)
	a.app.SetFocus(a.focusOrder[a.focusIdx])
}

// focusPanel focuses a specific primitive and updates the focus index.
func (a *App) focusPanel(p tview.Primitive) {
	for i, fp := range a.focusOrder {
		if fp == p {
			a.focusIdx = i
			a.app.SetFocus(p)
			return
		}
	}
	a.app.SetFocus(p)
}

// globalInput handles application-wide hotkeys (F-keys, Tab, Ctrl+C).
func (a *App) globalInput(ev *tcell.EventKey) *tcell.EventKey {
	switch ev.Key() {
	case tcell.KeyTab:
		a.cycleFocus()
		return nil
	case tcell.KeyBacktab:
		a.cycleFocusBack()
		return nil
	case tcell.KeyF2:
		a.openProjectDialog()
		return nil
	case tcell.KeyCtrlP:
		a.openFileFinder()
		return nil
	case tcell.KeyCtrlR:
		a.showRecents()
		return nil
	case tcell.KeyF3:
		a.attachDialog()
		return nil
	case tcell.KeyF4:
		a.showBreakpoints()
		return nil
	case tcell.KeyF5:
		a.doRunOrContinue()
		return nil
	case tcell.KeyF6:
		a.doStep(a.session.Next, "next")
		return nil
	case tcell.KeyF7:
		a.doStep(a.session.Step, "step")
		return nil
	case tcell.KeyF8:
		a.doStep(a.session.StepUp, "step up")
		return nil
	case tcell.KeyF9:
		row, _ := a.sourceView.GetSelection()
		a.toggleBreakpointAtRow(row)
		return nil
	case tcell.KeyF10:
		a.confirmQuit()
		return nil
	}
	if ev.Key() == tcell.KeyRune {
		// Digit keys jump focus to a panel — but not while typing in a field.
		if _, isInput := a.app.GetFocus().(*tview.InputField); !isInput {
			switch ev.Rune() {
			case '1':
				a.focusPanel(a.filesList)
				return nil
			case '2':
				a.focusPanel(a.bpList)
				return nil
			case '3':
				a.focusPanel(a.threadsList)
				a.refreshThreads()
				return nil
			case '4':
				a.focusPanel(a.varsList)
				a.refreshVars()
				return nil
			case '?':
				if !a.helpShown {
					a.showHelp()
					return nil
				}
			}
		}
	}
	return ev
}

// logConsoleSync appends a line to the jdb output panel synchronously. Must be
// called on the UI thread.
func (a *App) logConsoleSync(line string) {
	fmt.Fprintln(a.console, line)
	a.console.ScrollToEnd()
}

// logConsole appends a line to the jdb output panel from a background goroutine.
func (a *App) logConsole(line string) {
	a.app.QueueUpdateDraw(func() { a.logConsoleSync(line) })
}

// refreshStatus redraws the top status line from the current state. Safe to call
// from any goroutine; marshals onto the UI thread.
func (a *App) refreshStatus() {
	a.app.QueueUpdateDraw(a.refreshStatusSync)
}

// refreshStatusSync redraws the status line synchronously and must run on the UI
// thread (used during build, before the event loop is running).
func (a *App) refreshStatusSync() {
	projName := "no project"
	if a.proj != nil {
		projName = a.proj.ArtifactID
		if a.proj.GroupID != "" {
			projName = a.proj.GroupID + ":" + projName
		}
	}
	status := "no session"
	loc := ""
	mode := ""
	if a.session != nil {
		st := a.session.State()
		status = st.Status.String()
		mode = " [launch]"
		if a.session.Mode == debug.ModeAttach {
			mode = " [attach " + a.session.Host + ":" + a.session.Port + "]"
		}
		if st.Current != nil {
			loc = fmt.Sprintf("  at [yellow::b]%s.%s()[::-] line [yellow]%d", st.Current.Class, st.Current.Method, st.Current.Line)
		}
	}
	hint := "[yellow]?[-] help  [yellow]F2[-] open  [yellow]Ctrl+R[-] recents  [yellow]Ctrl+P[-] find  [yellow]F5[-] run/cont  [yellow]F6[-] over  [yellow]F7[-] into  [yellow]F8[-] out  [yellow]F9[-] bp  [yellow]1-4[-] panels  [yellow]Tab[-] focus  [yellow]F10[-] quit"
	fmt.Fprintf(a.status, " [::b]gojava[::-]  [green]%s[-]%s  status:[blue::b] %s[-]%s   %s",
		projName, mode, status, loc, hint)
	a.status.Highlight("")
}
