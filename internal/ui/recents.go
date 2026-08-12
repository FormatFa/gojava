package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/ljhtool/gojava/internal/recents"
)

// showRecents opens the "Recent Projects" start page. It lists the most
// recently opened projects (up to recents.MaxRecent); selecting one loads it,
// F2 opens the directory browser for a new project, and Esc dismisses the
// overlay to land on the empty main UI.
func (a *App) showRecents() {
	r := &recentsView{app: a, store: a.recents}
	r.build()
	r.refresh()
	a.pages.AddPage("recents", centered(r.flex, 78, 22), true, true)
	a.app.SetFocus(r.list)
}

// hideRecents removes the recents start page (UI thread).
func (a *App) hideRecents() {
	a.pages.RemovePage("recents")
}

// recentsView is the start-page widget tree for the recent projects picker.
type recentsView struct {
	app   *App
	store *recents.Store
	flex  *tview.Flex
	list  *tview.List
	help  *tview.TextView
}

func (r *recentsView) build() {
	r.list = tview.NewList().
		ShowSecondaryText(true).
		SetMainTextColor(tcell.ColorWhite).
		SetSelectedBackgroundColor(tcell.ColorDarkCyan)
	r.list.SetBorder(true).
		SetTitle(" Recent Projects ").
		SetTitleAlign(tview.AlignLeft)

	r.help = tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignLeft)
	r.help.SetBackgroundColor(tcell.ColorDefault)
	r.help.SetText(" [yellow]↑↓[-] select   [yellow]Enter[-] open   [yellow]F2[-] browse…   [yellow]Del[-] remove   [yellow]Esc[-] dismiss")

	r.flex = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(headerView(), 3, 0, false).
		AddItem(r.list, 0, 1, true).
		AddItem(r.help, 1, 0, false)

	r.list.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyEsc:
			r.app.hideRecents()
			return nil
		case tcell.KeyF2:
			r.app.hideRecents()
			r.app.openProjectDialog()
			return nil
		case tcell.KeyDelete, tcell.KeyCtrlD:
			r.removeCurrent()
			return nil
		}
		return ev
	})
}

func headerView() *tview.TextView {
	tv := tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignCenter)
	tv.SetBackgroundColor(tcell.ColorNavy)
	tv.SetText(" [::b]gojava[::-]  —  Java Maven debugger\n [gray]select a recent project, or press [yellow]F2[gray] to browse for a new one[-]")
	return tv
}

// refresh repopulates the list from the store. Items pointing at directories
// that no longer exist are shown dimmed with a "(missing)" tag.
func (r *recentsView) refresh() {
	projects := r.store.Load()
	r.list.Clear()

	if len(projects) == 0 {
		r.list.AddItem("[yellow]No recent projects yet.[-]", "Press F2 to browse for a Maven project.", 0, nil)
		r.list.AddItem("", "", 0, nil)
		r.list.AddItem("[aqua::b]► Press F2 to open a project directory…[-::-]", "", 0, func() {
			r.app.hideRecents()
			r.app.openProjectDialog()
		})
		return
	}

	for _, p := range projects {
		p := p
		main, sec := r.label(p)
		r.list.AddItem(main, sec, 0, func() {
			r.open(p)
		})
	}
}

func (r *recentsView) label(p recents.Project) (main, secondary string) {
	name := p.Name
	if name == "" {
		name = filepath.Base(p.Path)
	}
	if p.ArtifactID != "" && p.GroupID != "" {
		name = fmt.Sprintf("%s:%s", p.GroupID, p.ArtifactID)
	} else if p.ArtifactID != "" {
		name = p.ArtifactID
	}
	main = fmt.Sprintf("[green::b]%s[-::-]", name)
	secondary = p.Path
	if !pathExists(p.Path) {
		main = fmt.Sprintf("[red]%s[-] [red::d](missing)[-::-]", name)
		return main, secondary
	}
	secondary = fmt.Sprintf("%s   [gray]opened %s[-]", p.Path, relTime(p.LastUsed))
	return main, secondary
}

func (r *recentsView) open(p recents.Project) {
	if !pathExists(p.Path) {
		r.app.errorModal("Recent project missing",
			"Directory no longer exists:\n"+p.Path)
		r.refresh()
		return
	}
	r.app.hideRecents()
	r.app.loadAndStartProject(p.Path)
}

func (r *recentsView) removeCurrent() {
	idx := r.list.GetCurrentItem()
	projects := r.store.Load()
	if idx < 0 || idx >= len(projects) {
		return
	}
	removed := projects[idx]
	r.store.Remove(removed.Path)
	r.refresh()
	if r.list.GetItemCount() > 0 {
		if idx >= r.list.GetItemCount() {
			idx = r.list.GetItemCount() - 1
		}
		r.list.SetCurrentItem(idx)
	}
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// relTime renders a coarse "x ago" style relative timestamp for display.
func relTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return t.Format("2006-01-02")
	}
}
