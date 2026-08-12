package ui

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/ljhtool/gojava/internal/project"
)

// openFileFinder shows a fuzzy file-open dialog (Ctrl+P). Typing filters the
// project's source files by class/file name; Up/Down selects, Enter opens.
func (a *App) openFileFinder() {
	if a.proj == nil || len(a.proj.Sources) == 0 {
		a.logConsoleSync("[yellow]no project loaded — press F2 to open one first")
		return
	}
	f := &fileFinder{app: a}

	f.input = tview.NewInputField().
		SetLabel("Filter: ").
		SetLabelColor(tcell.ColorAqua).
		SetFieldBackgroundColor(tcell.ColorBlack).
		SetPlaceholder("type part of a class/file name — ↑↓ select, Enter open, Esc cancel")
	f.input.SetChangedFunc(func(text string) { f.filter(text) })
	f.input.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyDown:
			f.move(1)
			return nil
		case tcell.KeyUp:
			f.move(-1)
			return nil
		case tcell.KeyEnter:
			f.openSelected()
			return nil
		case tcell.KeyEsc:
			f.close()
			return nil
		}
		return ev
	})

	f.list = tview.NewList().ShowSecondaryText(false).SetMainTextColor(tcell.ColorWhite)

	f.flex = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(f.input, 1, 0, true).
		AddItem(f.list, 0, 1, false)
	f.flex.SetBorder(true).SetTitle(" Open File (Ctrl+P) ").SetTitleAlign(tview.AlignLeft)

	f.filter("")
	a.pages.AddPage("finder", centered(f.flex, 80, 24), true, true)
	a.app.SetFocus(f.input)
}

type fileFinder struct {
	app     *App
	flex    *tview.Flex
	input   *tview.InputField
	list    *tview.List
	matches []project.SourceFile
}

func (f *fileFinder) filter(text string) {
	q := strings.ToLower(strings.TrimSpace(text))
	f.matches = f.matches[:0]
	for _, sf := range f.app.proj.Sources {
		if q == "" ||
			strings.Contains(strings.ToLower(sf.FQN), q) ||
			strings.Contains(strings.ToLower(sf.Name), q) ||
			strings.Contains(strings.ToLower(sf.Path), q) {
			f.matches = append(f.matches, sf)
			if len(f.matches) >= 200 {
				break
			}
		}
	}
	cur := f.list.GetCurrentItem()
	f.list.Clear()
	for _, sf := range f.matches {
		sf := sf
		f.list.AddItem(f.label(sf), sf.Path, 0, func() { f.open(sf) })
	}
	if cur >= f.list.GetItemCount() {
		cur = 0
	}
	if f.list.GetItemCount() > 0 {
		f.list.SetCurrentItem(cur)
	}
}

func (f *fileFinder) label(sf project.SourceFile) string {
	if sf.Pkg != "" {
		return "[gray]" + sf.Pkg + ".[-][white::b]" + sf.Name + "[-::-]"
	}
	return sf.Name
}

func (f *fileFinder) move(delta int) {
	n := f.list.GetItemCount()
	if n == 0 {
		return
	}
	idx := (f.list.GetCurrentItem() + delta + n) % n
	f.list.SetCurrentItem(idx)
}

func (f *fileFinder) openSelected() {
	idx := f.list.GetCurrentItem()
	if idx < 0 || idx >= len(f.matches) {
		return
	}
	f.open(f.matches[idx])
}

func (f *fileFinder) open(sf project.SourceFile) {
	path, fqn := sf.Path, sf.FQN
	f.close()
	f.app.loadSource(path, fqn)
}

func (f *fileFinder) close() {
	f.app.pages.RemovePage("finder")
}
