package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type paletteItem struct {
	title, detail string
	keys, alias   string
	run           func()
}

type paletteResult struct {
	paletteItem
	glyph *icon
	group string
}

func (a *app) paletteResults(query string) []paletteResult {
	var results []paletteResult
	terms := strings.Fields(strings.ToLower(query))
	group := "Quick actions"
	add := func(glyph *icon, item paletteItem) {
		haystack := strings.ToLower(item.title + " " + item.detail + " " + item.alias)
		for _, term := range terms {
			if !strings.Contains(haystack, term) {
				return
			}
		}
		results = append(results, paletteResult{item, glyph, group})
	}
	add(iconNewChat, paletteItem{title: "New chat", keys: "⌘N", run: a.newChat})
	if len(terms) > 0 {
		add(iconNewChat, paletteItem{title: "New chat outside a project", run: a.newLooseChat})
	}
	add(iconOpened, paletteItem{title: "Open folder", keys: "⌘O", run: a.addProject})
	if len(terms) > 0 {
		a.paletteActions(add)
	}
	group = "Chats"
	for _, item := range a.assistants.Get() {
		detail := "Assistant"
		if host := a.host(item.Host); host != nil {
			detail = host.title()
		}
		add(iconChat, paletteItem{title: item.Name, detail: detail, run: func() { a.openAssistant(item) }})
	}
	for i, thread := range a.threads.Get() {
		if len(terms) == 0 && i == 8 {
			break
		}
		add(iconChat, paletteItem{title: thread.Title, alias: thread.OriginalTitle, detail: a.threadPlace(thread), run: func() { a.open(thread) }})
	}
	if len(terms) > 0 {
		for _, item := range a.paletteFiles(query) {
			results = append(results, paletteResult{item, iconFolder, "Files"})
		}
	}
	return results
}

// paletteActions are those shown once something is typed.
func (a *app) paletteActions(add func(*icon, paletteItem)) {
	add(iconSettings, paletteItem{title: "Open Settings", keys: "⌘,", run: func() { a.openSettings("general") }})
	add(iconKeyboard, paletteItem{title: "Keyboard shortcuts", detail: "Settings", run: func() { a.openSettings("shortcuts") }})
	add(iconRefresh, paletteItem{title: "Refresh chats", keys: "⌘R", run: a.refresh})
	if a.sidebarVisible() {
		add(iconSidebar, paletteItem{title: "Hide sidebar", keys: "⌘B", run: a.toggleSidebar})
	} else {
		add(iconSidebar, paletteItem{title: "Show sidebar", keys: "⌘B", run: a.toggleSidebar})
	}
	c := a.current.Get()
	project := a.project.Get()
	if c.workspace != "" {
		project = c.workspace
	}
	if c.assistant == "" && c.workRun == "" && c.host == "" && a.elsewhere(c) == "" && project != "" {
		review := "Show Code Review"
		if a.changesShown() {
			review = "Hide Code Review"
		}
		add(iconReview, paletteItem{title: review, keys: "⇧⌘R", run: a.toggleReview})
		add(iconTerminal, paletteItem{title: "Open terminal", keys: "⌘J", run: a.openTerminal})
	}
	if c.ordinary() && c.isNew() {
		add(iconComputer, paletteItem{title: "Choose where this chat works", detail: "Runtime and Computer", run: func() { a.destinationMenu.Set(true) }})
	}
	if a.skillWorkspace(c) != "" && c.live.Get() == nil {
		add(iconBolt, paletteItem{title: "Choose a skill", run: a.openSkillPicker})
	}
}

func (a *app) mountPalette() {
	window := ui.Current()
	open := ui.NewSignal(false)
	ui.Shortcut(ui.Cmd, ui.KeyK, func() {
		if a.settings.Peek() == "" {
			a.loadPaletteFiles()
			open.Set(true)
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		query, selected := ui.NewSignal(""), ui.NewSignal(0)
		items := ui.NewMemoFunc(func() []paletteResult { return a.paletteResults(strings.TrimSpace(query.Get())) }, nil)
		var rows []ui.Element
		dismiss := func() { open.Set(false) }
		run := func(item paletteResult) {
			dismiss()
			window.Post(item.run)
		}
		ui.Shortcut(ui.Cmd, ui.KeyK, dismiss)
		size := window.Size()
		top := func() float32 { return max(20, size.Get().Height*0.283-topBarHeight/2) }
		backdrop.Style(s.Justify(s.Start), s.Dynamic(func() s.Attr { return s.Padding(top(), 20, 20) }), s.Background(s.RGBA(0, 0, 0, 0.135)))
		panel.Label("Command Palette").Style(stylePopover, s.Width(s.Fill), s.MaxWidth(768), s.Background(colPalette), s.BorderWidth(0), s.Radius(18), s.Padding(0), s.Gap(0), s.TextColor(colText)).Children(func() {
			ui.TextInput(query).Placeholder("Search chats, actions, and project files").OnChange(func() {
				selected.Set(0)
			}).OnTextKey(func(k ui.TextKey) bool {
				return paletteKey(k, items.Get(), rows, selected, run)
			}).Label("Search").Style(styleField, s.Width(s.Fill), s.Height(50), s.NoShrink(true), s.Padding(0, 17), s.FontSize(16), s.Background(s.Transparent), s.BorderWidth(0),
				s.PlaceholderColor(colMuted), s.Focused(s.BorderWidth(0))).Focus()
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(colEdge))
			ui.Dynamic(func() {
				list := items.Get()
				rows = nil
				if len(list) == 0 {
					ui.Text("No matching chats, files, or actions").Style(s.Padding(18, 17), s.FontSize(13), s.TextColor(colMuted))
					return
				}
				ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(func() float32 { return max(120, min(440, size.Get().Height-top()-72)) })).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(0, 5, 5, 5)).Children(func() {
						group := ""
						for i, result := range list {
							if result.group != group {
								group = result.group
								ui.Text(group).Style(s.FontSize(13), s.TextColor(colMuted), s.Padding(9, 11, 4, 11))
							}
							rows = append(rows, paletteRow(result, func() bool { return i == min(selected.Get(), len(list)-1) }, func() { run(result) }))
						}
					})
				})
			})
		})
	})
}

func paletteRow(result paletteResult, chosen func() bool, click func()) ui.Element {
	return ui.Row().Label(result.title).Role(ui.RoleButton).Tooltip(result.detail).Style(styleMenuItem, s.Height(35), s.Padding(0, 10), s.Gap(9), s.Radius(11),
		s.Hover(s.Background(colOver)), s.When(chosen, s.Background(colPressed), s.TextColor(colText), s.Hover(s.Background(colPressed)))).OnClick(click).Children(func() {
		iconView(result.glyph, colSecondary).Style(square(15))
		ui.Text(result.title).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(14))
		if result.detail != "" {
			ui.Text(result.detail).Style(s.MaxWidth(280), s.MinWidth(0), s.SingleLine(true), s.FontSize(13), s.TextColor(colMuted))
		}
		if result.keys != "" {
			keyPill(result.keys)
		}
	})
}

func paletteKey(k ui.TextKey, list []paletteResult, rows []ui.Element, selected *ui.Signal[int], run func(paletteResult)) bool {
	if k.Mods != 0 || (k.Key != ui.KeyUp && k.Key != ui.KeyDown && k.Key != ui.KeyEnter) {
		return false
	}

	if n := len(list); n > 0 {
		i := min(selected.Peek(), n-1)
		if k.Key == ui.KeyEnter {
			run(list[i])
			return true
		}
		delta := 1
		if k.Key == ui.KeyUp {
			delta = -1
		}
		i = (i + n + delta) % n
		selected.Set(i)
		if i < len(rows) {
			rows[i].ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	}
	return true
}

func keyPill(keys string) {
	ui.Box().Style(s.Height(16), s.Padding(0, 6), s.Radius(8), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Background(colPressed)).Children(func() {
		ui.Text(keys).Style(s.FontSize(11.5), s.TextColor(colSecondary))
	})
}
