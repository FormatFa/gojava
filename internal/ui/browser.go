package ui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// dirBrowser is a modal directory navigator. The user walks the filesystem and
// picks a folder (typically the root of a Maven project) via the onPick callback.
type dirBrowser struct {
	flex   *tview.Flex
	app    *App
	path   string
	list   *tview.List
	header *tview.TextView
	onPick func(string)
}

func newDirBrowser(app *App, start string, onPick func(string)) *dirBrowser {
	b := &dirBrowser{app: app, onPick: onPick}
	b.header = tview.NewTextView().SetDynamicColors(true)
	b.header.SetBackgroundColor(tcell.ColorNavy)

	b.list = tview.NewList().ShowSecondaryText(false)
	b.list.SetMainTextColor(tcell.ColorWhite)

	b.flex = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(b.header, 2, 0, false).
		AddItem(b.list, 0, 1, true)
	b.flex.SetBorder(true).SetTitle(" Open Project Directory ").SetTitleAlign(tview.AlignLeft)

	b.list.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyEsc:
			b.close()
			return nil
		case tcell.KeyBackspace, tcell.KeyBackspace2:
			b.up()
			return nil
		case tcell.KeyRune:
			switch ev.Rune() {
			case 'o', 'O':
				b.pick()
				return nil
			case 'u', 'U', '-':
				b.up()
				return nil
			}
		}
		return ev
	})

	b.open(start)
	return b
}

func (b *dirBrowser) open(path string) {
	b.path = path
	entries, err := os.ReadDir(path)
	if err != nil {
		b.setHeader("[red]cannot read: " + err.Error())
		b.list.Clear()
		return
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			name := e.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			dirs = append(dirs, name)
		}
	}
	sort.Strings(dirs)

	isMaven := fileExists(filepath.Join(path, "pom.xml"))
	b.setHeader(headerText(path, isMaven))

	b.list.Clear()
	b.list.AddItem("[gray].. (up)[-]", "", 0, func() { b.up() })
	for _, d := range dirs {
		d := d
		full := filepath.Join(path, d)
		label := "📁 " + d
		if fileExists(filepath.Join(full, "pom.xml")) {
			label = "[green]" + d + " (maven)[-]"
		}
		b.list.AddItem(label, full, 0, func() { b.open(full) })
	}
	b.list.AddItem("", "", 0, nil)
	b.list.AddItem("[yellow::b]► Open this directory as project (o) [::-]", "", 0, func() { b.pick() })
}

// setHeader updates the browser header. Runs on the UI thread (browser input
// handlers), so it mutates the widget directly.
func (b *dirBrowser) setHeader(text string) {
	b.header.Clear()
	b.header.Write([]byte(text))
}

func (b *dirBrowser) up() {
	parent := filepath.Dir(b.path)
	if parent == b.path {
		return
	}
	b.open(parent)
}

func (b *dirBrowser) pick() {
	pick := b.onPick
	b.close()
	if pick != nil {
		pick(b.path)
	}
}

func (b *dirBrowser) close() {
	b.app.pages.RemovePage("browser")
}

func (b *dirBrowser) show() {
	b.app.pages.AddPage("browser", b.flex, true, true)
	b.app.app.SetFocus(b.list)
}

func headerText(path string, isMaven bool) string {
	tag := "[gray]not a maven project[-]"
	if isMaven {
		tag = "[green::b]maven project detected[-]"
	}
	return " [white::b]" + path + "[::-]\n " + tag + "   |  [yellow]Enter[-] open  [yellow]o[-] select  [yellow]U/-[-] up  [yellow]Esc[-] cancel"
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
