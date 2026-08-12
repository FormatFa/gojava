package ui

import (
	"fmt"
	"os"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/ljhtool/gojava/internal/jdb"
	"github.com/ljhtool/gojava/internal/project"
)

const (
	colMarker = iota
	colLine
	colCode
)

// loadSource opens the given file into the source table with line numbers and
// applies current breakpoint/execution markers. Must run on the UI thread.
func (a *App) loadSource(path string, class string) {
	data, err := os.ReadFile(path)
	if err != nil {
		a.logConsole("[red]failed to read " + path + ": " + err.Error())
		return
	}
	a.currentFile = path
	a.currentClass = class
	a.loadedLines = strings.Split(string(data), "\n")
	a.sourceView.SetTitle(" Source: " + shorten(class, path) + " ")
	a.renderSource()
}

func shorten(class, path string) string {
	if class != "" {
		return class
	}
	return path
}

// renderSource redraws the table rows for the currently loaded file. Must run on
// the UI thread.
func (a *App) renderSource() {
	t := a.sourceView
	t.Clear()
	bps := a.fileBPs[a.currentFile]
	lines := a.loadedLines
	for i, code := range lines {
		lineNo := i + 1
		marker := "  "
		markerColor := tcell.ColorDefault
		if bps != nil && bps[lineNo] {
			marker = "● "
			markerColor = tcell.ColorRed
		}
		if a.currentLine == lineNo && a.currentFile != "" {
			marker = "▶ "
			markerColor = tcell.ColorYellow
		}

		t.SetCell(i, colMarker, tview.NewTableCell(marker).
			SetTextColor(markerColor).
			SetSelectable(false))

		lnCell := tview.NewTableCell(fmt.Sprintf("%4d ", lineNo)).
			SetTextColor(tcell.ColorDarkGray).
			SetSelectable(false)
		t.SetCell(i, colLine, lnCell)

		codeCell := tview.NewTableCell(strings.TrimRight(code, "\r")).
			SetTextColor(tcell.ColorWhite)
		if a.currentLine == lineNo && a.currentFile != "" {
			codeCell.SetBackgroundColor(tcell.NewRGBColor(40, 50, 80)).
				SetTextColor(tcell.ColorWhite)
		}
		t.SetCell(i, colCode, codeCell)
	}
	// jump to the current line if present
	if a.currentLine > 0 && a.currentLine <= len(lines) {
		t.Select(a.currentLine-1, colCode)
	} else if len(lines) > 0 {
		t.Select(0, colCode)
	}
}

// toggleBreakpointAtRow toggles a breakpoint at the source line corresponding to
// the given table row (1-based line number = row+1).
func (a *App) toggleBreakpointAtRow(row int) {
	if a.currentFile == "" || a.currentClass == "" {
		a.logConsoleSync("[yellow]open a source file first")
		return
	}
	if a.session == nil {
		a.logConsoleSync("[yellow]no active debug session — start one with F2/F3 first")
		return
	}
	line := row + 1
	class := a.currentClass
	if a.fileBPs[a.currentFile] == nil {
		a.fileBPs[a.currentFile] = make(map[int]bool)
	}
	spec := fmt.Sprintf("%s:%d", class, line)

	if a.fileBPs[a.currentFile][line] {
		// remove
		go func() {
			if err := a.session.RemoveBreakpoint(spec); err != nil {
				a.logConsole("[red]clear breakpoint: " + err.Error())
			}
			a.refreshStatus()
		}()
	} else {
		go func() {
			if _, err := a.session.StopAt(class, line); err != nil {
				a.logConsole("[red]set breakpoint: " + err.Error())
			} else {
				a.logConsole(fmt.Sprintf("[green]breakpoint set at %s:%d", class, line))
			}
			a.refreshStatus()
		}()
	}
}

// markCurrent updates the execution location and ensures the right file is
// shown. Called from the session event goroutine, so it marshals all UI work
// onto the UI thread via QueueUpdateDraw.
func (a *App) markCurrent(loc *jdb.StopLocation) {
	a.app.QueueUpdateDraw(func() {
		if loc == nil {
			a.currentLine = 0
			a.renderSource()
			return
		}
		path := ""
		class := loc.Class
		if a.proj != nil {
			if sf, ok := a.proj.FindSourceByClass(class); ok {
				path = sf.Path
				class = sf.FQN
			}
		}
		a.currentLine = loc.Line
		if path != "" && path != a.currentFile {
			a.loadSource(path, class)
			return
		}
		if a.currentClass == "" {
			a.currentClass = class
		}
		a.renderSource()
	})
}

// showLocationFromProject opens a file when the user picks it from the sidebar.
func (a *App) openSourceFile(sf project.SourceFile) {
	a.loadSource(sf.Path, sf.FQN)
}
