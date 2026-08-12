package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rivo/tview"

	"github.com/ljhtool/gojava/internal/debug"
	"github.com/ljhtool/gojava/internal/jdb"
	"github.com/ljhtool/gojava/internal/project"
	"github.com/ljhtool/gojava/internal/recents"
)

// openProjectDialog opens the directory browser; selecting a Maven project
// loads it and starts a launch-mode session (suspended, awaiting `run`).
func (a *App) openProjectDialog() {
	cwd, _ := filepath.Abs(".")
	br := newDirBrowser(a, cwd, func(dir string) {
		a.loadAndStartProject(dir)
	})
	br.show()
}

// loadAndStartProject loads the Maven project and starts a suspended launch
// session. Called on the UI thread (from the directory browser or startup), so
// the loading modal is shown synchronously; the slow compile/jdb work runs in a
// goroutine.
func (a *App) loadAndStartProject(dir string) {
	a.infoModalSync("Loading", "Loading Maven project...\n"+dir)
	go func() {
		proj, err := project.Load(dir)
		if err != nil {
			a.errorModal("Open project", err.Error())
			return
		}
		if len(proj.Sources) == 0 {
			a.errorModal("Open project", "No .java sources found under "+proj.SrcDir)
			return
		}
		a.app.QueueUpdateDraw(func() {
			a.proj = proj
			a.openDefaultFile()
		})
		a.populateSidebar()
		a.recordRecent(proj)

		// Compile then start the session (jdb launched, VM suspended).
		sess := debug.NewSession(proj)
		a.installSessionHooks(sess)
		a.app.QueueUpdateDraw(func() {
			a.session = sess
			a.hasRun = false
		})
		a.refreshStatus()
		a.closeModal("modal")

		a.logConsole(fmt.Sprintf("[green]project loaded: %s:%s (%d source files)", proj.GroupID, proj.ArtifactID, len(proj.Sources)))
		a.logConsole(fmt.Sprintf("[green]detected main class: [yellow]%s", proj.MainClass))

		// gojava does not compile the project itself — the user is expected to
		// have built it (e.g. via their IDE or `mvn compile`) before opening it
		// here. We only check that the compiled output exists so jdb can launch.
		if !proj.IsCompiled() {
			a.errorModal("Not compiled",
				"No target/classes found.\n"+
					"Build the project first (e.g. `mvn compile` in your IDE or terminal),\n"+
					"then reopen it here.")
			return
		}
		a.logConsole("[green]target/classes found. starting jdb (suspended)...")
		if err := sess.Start(); err != nil {
			a.errorModal("Start session", err.Error())
			return
		}
		a.logConsole(fmt.Sprintf("[green]jdb ready. set breakpoints and press [yellow]F5[green] to run."))
		a.refreshStatus()
	}()
}

// attachDialog collects host/port (and optional project dir) and attaches.
func (a *App) attachDialog() {
	form := tview.NewForm()
	form.SetBorder(true).SetTitle(" Attach to running VM ").SetTitleAlign(tview.AlignLeft)
	form.AddInputField("Host", "localhost", 20, nil, nil)
	form.AddInputField("Port", "5005", 8, nil, nil)
	form.AddInputField("Project dir (optional, for sources)", "", 40, nil, nil)
	form.AddButton("Attach", func() {
		host := form.GetFormItem(0).(*tview.InputField).GetText()
		port := form.GetFormItem(1).(*tview.InputField).GetText()
		dir := strings.TrimSpace(form.GetFormItem(2).(*tview.InputField).GetText())
		a.closeModalSync("modal")
		a.startAttach(host, port, dir)
	})
	form.AddButton("Cancel", func() { a.closeModalSync("modal") })
	form.SetFocus(0)
	a.showModal("modal", form, 60, 16)
}

// startAttach loads an optional project (for source resolution) then attaches
// jdb to the given address. All slow work and UI mutation happens in a goroutine
// so the dialog button handler (UI thread) returns immediately.
func (a *App) startAttach(host, port, dir string) {
	go func() {
		if dir != "" {
			if proj, err := project.Load(dir); err == nil {
				a.app.QueueUpdateDraw(func() { a.proj = proj })
				a.populateSidebar()
				a.recordRecent(proj)
			} else {
				a.logConsole("[yellow]project load skipped: " + err.Error())
			}
		}
		sess := debug.NewAttachSession(a.proj, host, port)
		a.installSessionHooks(sess)
		a.app.QueueUpdateDraw(func() {
			a.session = sess
			a.hasRun = true // VM is already running in attach mode
		})
		a.refreshStatus()
		a.logConsole(fmt.Sprintf("[green]attaching jdb to %s:%s ...", host, port))
		if err := sess.Start(); err != nil {
			a.errorModal("Attach", err.Error())
			return
		}
		a.logConsole("[green]attached. press [yellow]F5[green] to continue, F9 to toggle breakpoints.")
		a.refreshStatus()
	}()
}

// recordRecent adds (or bumps) the project in the recent-projects store so it
// appears on the start page next launch. Best-effort: a nil store (e.g. in
// tests) is silently ignored.
func (a *App) recordRecent(proj *project.Maven) {
	if a.recents == nil || proj == nil {
		return
	}
	a.recents.Add(recents.Project{
		Path:       proj.Root,
		Name:       proj.ArtifactID,
		GroupID:    proj.GroupID,
		ArtifactID: proj.ArtifactID,
	})
}

// installSessionHooks wires the session's state/event callbacks into the UI.
func (a *App) installSessionHooks(sess *debug.Session) {
	sess.OnEvent = func(ev jdb.Event) {
		switch ev.Type {
		case jdb.EventOutput:
			a.logConsole("[gray]" + ev.Text)
		case jdb.EventVMStart:
			a.logConsole("[green]VM started")
		case jdb.EventVMDeath:
			a.logConsole("[red]" + ev.Text)
		}
	}
	sess.OnState = func(st debug.State) {
		a.applySessionState(st)
	}
}

// runCommand sends a free-form command typed in the input field.
func (a *App) runCommand(cmd string) {
	if a.session == nil {
		a.logConsole("[yellow]no active session")
		return
	}
	go func() {
		out, err := a.session.Exec(cmd)
		if err != nil {
			a.logConsole("[red]" + err.Error())
			return
		}
		for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
			if line != "" {
				a.logConsole("[white]" + line)
			}
		}
	}()
}

// doRunOrContinue issues `run` on first invocation (launch mode) then `cont`.
func (a *App) doRunOrContinue() {
	if a.session == nil {
		a.logConsoleSync("[yellow]no active session")
		return
	}
	go func() {
		var out string
		var err error
		if !a.hasRun && a.session.Mode == debug.ModeLaunch {
			out, err = a.session.Run()
			if err == nil {
				a.hasRun = true
			}
		} else {
			out, err = a.session.Cont()
		}
		if err != nil {
			a.logConsole("[red]" + err.Error())
			return
		}
		if strings.TrimSpace(out) != "" {
			a.logConsole("[white]" + strings.TrimSpace(out))
		}
	}()
}

// doStep runs a stepping command in a goroutine.
func (a *App) doStep(fn func() (string, error), name string) {
	if a.session == nil {
		a.logConsoleSync("[yellow]no active session")
		return
	}
	go func() {
		out, err := fn()
		if err != nil {
			a.logConsole("[red]"+name+": "+err.Error())
			return
		}
		if strings.TrimSpace(out) != "" {
			a.logConsole("[white]" + strings.TrimSpace(out))
		}
	}()
}

// ---------- modals ----------

func (a *App) showModal(name string, p tview.Primitive, width, height int) {
	wrap := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().
			AddItem(nil, 0, 1, false).
			AddItem(p, width, 0, true).
			AddItem(nil, 0, 1, false), height, 0, true).
		AddItem(nil, 0, 1, false)
	a.pages.AddPage(name, wrap, true, true)
	a.app.SetFocus(p)
}

// closeModalSync removes a page synchronously on the UI thread.
func (a *App) closeModalSync(name string) {
	a.pages.RemovePage(name)
}

// closeModal removes a page from a background goroutine.
func (a *App) closeModal(name string) {
	a.app.QueueUpdateDraw(func() { a.closeModalSync(name) })
}

// addModalSync adds a centered modal page synchronously on the UI thread.
func (a *App) addModalSync(name string, m tview.Primitive) {
	a.pages.AddPage(name, modalCenterPrim(m), true, true)
	a.app.SetFocus(m)
}

// infoModal shows an informational modal. Safe to call from a goroutine.
func (a *App) infoModal(title, msg string) {
	modal := tview.NewModal().
		SetText(msg).
		AddButtons([]string{"OK"}).
		SetDoneFunc(func(int, string) { a.closeModalSync("modal") })
	a.app.QueueUpdateDraw(func() { a.addModalSync("modal", modal) })
}

// infoModalSync shows an informational modal synchronously on the UI thread.
func (a *App) infoModalSync(title, msg string) {
	modal := tview.NewModal().
		SetText(msg).
		AddButtons([]string{"OK"}).
		SetDoneFunc(func(int, string) { a.closeModalSync("modal") })
	a.addModalSync("modal", modal)
}

// errorModal shows an error modal. Safe to call from a goroutine.
func (a *App) errorModal(title, msg string) {
	a.logConsole("[red]" + title + ": " + msg)
	modal := tview.NewModal().
		SetText("[red::b]" + title + "[-::-]\n\n" + truncate(msg, 800)).
		AddButtons([]string{"OK"}).
		SetDoneFunc(func(int, string) { a.closeModalSync("modal") })
	a.app.QueueUpdateDraw(func() { a.addModalSync("modal", modal) })
}

func (a *App) confirmQuit() {
	if a.session != nil {
		a.session.Stop()
	}
	a.app.Stop()
}

func modalCenterPrim(m tview.Primitive) tview.Primitive {
	return tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(nil, 0, 1, false).
			AddItem(m, 0, 1, true).
			AddItem(nil, 0, 1, false), 0, 1, true).
		AddItem(nil, 0, 1, false)
}

// centered wraps a primitive so it appears centered on screen at a fixed size.
func centered(p tview.Primitive, width, height int) tview.Primitive {
	hbox := tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(p, width, 0, true).
		AddItem(nil, 0, 1, false)
	return tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(hbox, height, 0, true).
		AddItem(nil, 0, 1, false)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
