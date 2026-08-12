package ui

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// helpText lists every keybinding shown by the "?" overlay.
const helpText = `[::b]gojava — keybindings[::-]

[yellow::b]Project / files[-::-]
  F2            open a project directory
  Ctrl+R        recent projects (start page)
  Ctrl+P        find / open a file (fuzzy)
  F3            attach to a running VM

[yellow::b]Running & stepping[-::-]
  F5            run (launch) / continue
  F6            step over
  F7            step into
  F8            step out

[yellow::b]Breakpoints[-::-]
  F9            toggle breakpoint at the source cursor
  F4            refresh & focus the breakpoints panel

[yellow::b]Panels (all visible at once)[-::-]
  1             focus Sources
  2             focus Breakpoints
  3             focus Threads      (r = refresh)
  4             focus Variables    (r = refresh)
  Enter         open file / jump to bp / switch thread / inspect variable

[yellow::b]Misc[-::-]
  ?             toggle this help
  Tab / S-Tab   cycle focus through all panels
  jdb>          type any jdb command (stop at, print, where, locals, ...)
  F10           quit

[dim]Layout: Sources+Breakpoints (left), Source (center),
Threads+Variables (right), jdb output (bottom).[-]
Press ?, Esc or Enter to close this help.`

// showHelp opens (or, if already open, the overlay closes itself via its input
// capture) the keybindings overlay. Runs on the UI thread.
func (a *App) showHelp() {
	if a.helpShown {
		a.closeHelp()
		return
	}
	tv := tview.NewTextView().
		SetDynamicColors(true).
		SetScrollable(true).
		SetWrap(false)
	tv.SetBorder(true).
		SetTitle(" Help ").
		SetTitleAlign(tview.AlignLeft)
	tv.SetText(helpText)

	tv.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyEsc, tcell.KeyEnter:
			a.closeHelp()
			return nil
		}
		if ev.Key() == tcell.KeyRune && (ev.Rune() == '?' || ev.Rune() == 'q') {
			a.closeHelp()
			return nil
		}
		return ev
	})

	a.helpShown = true
	a.pages.AddPage("help", centered(tv, 72, 26), true, true)
	a.app.SetFocus(tv)
}

// closeHelp removes the help overlay (UI thread).
func (a *App) closeHelp() {
	a.helpShown = false
	a.pages.RemovePage("help")
}
