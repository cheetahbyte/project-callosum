package main

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type skillMenuMode int

const (
	skillsClosed skillMenuMode = iota
	skillsSlash
	skillsPicker
	skillsAdd
)

// menuEntry is a row of the menu above the composer.
type menuEntry struct {
	group, label, title, detail, keys string
	glyph                             *icon
	run                               func()
}

type skillMenu struct {
	app     *app
	chat    *chat
	field   *ui.TextAreaElement
	mode    *ui.Signal[skillMenuMode]
	index   *ui.Signal[int]
	items   *ui.Signal[[]runtime.SkillItem]
	rows    []ui.Element
	request uint64
}

func newSkillMenu(a *app, c *chat) *skillMenu {
	return &skillMenu{app: a, chat: c, mode: ui.NewSignal(skillsClosed), index: ui.NewSignal(0), items: ui.NewSignalFunc[[]runtime.SkillItem](nil, nil)}
}

func (a *app) skillWorkspace(c *chat) string {
	if c.host != "" || c.assistant != "" || c.workOf != "" || c.workRun != "" || a.destinationOf(c).Host != "" {
		return ""
	}
	if c.workspace != "" {
		return c.workspace
	}
	return a.project.Get()
}

func (a *app) openSkillPicker() {
	if a.showSkills != nil {
		a.showSkills()
	}
}

func (m *skillMenu) visible() bool {
	mode := m.mode.Get()
	switch mode {
	case skillsAdd:
		return true
	case skillsPicker:
		return m.chat.live.Get() == nil
	case skillsSlash:
		return m.chat.live.Get() == nil && strings.HasPrefix(m.chat.draft.Get(), "/")
	default:
		return false
	}
}

func (m *skillMenu) openPicker() {
	if m.field.Valid() && m.app.current.Peek() == m.chat && m.chat.live.Peek() == nil && m.app.skillWorkspace(m.chat) != "" {
		m.load(skillsPicker)
		m.field.Focus()
	}
}

func (m *skillMenu) toggleAdd() {
	if m.mode.Peek() == skillsAdd {
		m.mode.Set(skillsClosed)
		return
	}
	if m.chat.live.Peek() == nil && m.app.skillWorkspace(m.chat) != "" {
		m.load(skillsAdd)
	} else {
		m.request++
		m.index.Set(0)
		m.items.Set([]runtime.SkillItem{})
		m.mode.Set(skillsAdd)
	}
	m.field.Focus()
}

func (m *skillMenu) entries() []menuEntry {
	var entries []menuEntry
	group := ""
	if m.mode.Get() == skillsAdd {
		group = "Skills"
		if m.chat.live.Get() != nil && takesSides(m.chat) {
			return []menuEntry{
				{group: "While working", label: "New side chat", title: "Side chat", keys: "/side", glyph: iconChat, run: func() { m.app.openSide(m.chat, "") }},
				{group: "While working", label: "Queue message", title: "Queue message", keys: "⌥↩", glyph: iconSend, run: func() { m.app.optionEnter(m.chat) }},
			}
		}
		if m.app.elsewhere(m.chat) == "" {
			entries = append(entries, menuEntry{group: "Add", label: "Attach files", title: "Attach files", keys: "⌘U", glyph: iconAttach, run: func() { m.app.attachFiles(m.chat) }})
		}
		if m.chat.isNew() && m.chat.place == nil && m.app.destinationOf(m.chat).Host == "" {
			entries = append(entries, menuEntry{group: "Add", label: "Work in a project", title: "Work in a project", detail: "Choose project for new chats", glyph: iconFolder,
				run: func() { m.app.projectMenu.Set(true) }})
		}
	}
	for _, item := range m.matches() {
		entries = append(entries, menuEntry{group: group, label: item.Name, title: "/skill:" + item.Name, detail: item.Description, glyph: iconBolt, run: func() { m.insert(item.Name) }})
	}
	return entries
}

func (m *skillMenu) edit() {
	text := m.chat.draft.Peek()
	if text == "/side" || m.chat.live.Peek() != nil || m.app.skillWorkspace(m.chat) == "" || !strings.HasPrefix(text, "/") || strings.ContainsAny(text[1:], "/ \t\n") {
		m.mode.Set(skillsClosed)
		return
	}
	m.index.Set(0)
	if m.mode.Peek() != skillsSlash {
		m.load(skillsSlash)
	}
}

func (m *skillMenu) load(mode skillMenuMode) {
	project := m.app.skillWorkspace(m.chat)
	window := m.app.ui
	m.request++
	request := m.request
	m.index.Set(0)
	m.items.Set(nil)
	m.mode.Set(mode)
	go func() {
		items := m.app.back.runtime(project).ReadSkills(false).Skills
		window.Post(func() {
			if m.field.Valid() && request == m.request && project == m.app.skillWorkspace(m.chat) {
				m.items.Set(items)
			}
		})
	}()
}

func (m *skillMenu) choose(entry menuEntry) {
	if m.visible() {
		entry.run()
		m.mode.Set(skillsClosed)
	}
}

func (m *skillMenu) insert(name string) {
	mode := m.mode.Peek()
	draft := m.chat.draft.Peek()
	replacement := "/skill:" + name + " "
	if mode != skillsSlash {
		_, _, command := parseSkillSubmission(draft)
		if command {
			word, rest := cutSubmissionWord(strings.TrimLeftFunc(draft, unicode.IsSpace))
			if word == "/skill" {
				_, rest = cutSubmissionWord(strings.TrimLeftFunc(rest, unicode.IsSpace))
			}
			draft = strings.TrimLeftFunc(rest, unicode.IsSpace)
		}
		replacement += draft
	}
	m.field.ReplaceText(0, utf8.RuneCountInString(m.chat.draft.Peek()), replacement)
	m.field.Focus()
}

func (m *skillMenu) matches() []runtime.SkillItem {
	var q string
	if m.mode.Get() == skillsSlash {
		q = strings.TrimPrefix(strings.TrimPrefix(m.chat.draft.Get(), "/skill:"), "/")
	}
	q = strings.ToLower(q)
	var matches []runtime.SkillItem
	for _, item := range m.items.Get() {
		if strings.Contains(item.Name, q) {
			matches = append(matches, item)
		}
	}
	return matches
}

func (m *skillMenu) key(k ui.TextKey) bool {
	if k.Mods != 0 || !m.visible() {
		return false
	}
	if k.Key == ui.KeyEscape {
		m.mode.Set(skillsClosed)
		return true
	}
	if k.Key != ui.KeyTab && k.Key != ui.KeyEnter && k.Key != ui.KeyUp && k.Key != ui.KeyDown {
		return false
	}
	entries := m.entries()
	n := len(entries)
	if n == 0 {
		return true
	}
	i := min(m.index.Peek(), n-1)
	switch k.Key {
	case ui.KeyEnter, ui.KeyTab:
		m.choose(entries[i])
		return true
	case ui.KeyDown:
		i = (i + 1) % n
	case ui.KeyUp:
		i = (i + n - 1) % n
	default:
		return false
	}
	m.index.Set(i)
	if i < len(m.rows) {
		m.rows[i].ScrollIntoView(ui.ScrollIntoViewOptions{})
	}
	return true
}

func (m *skillMenu) view() {
	ui.Show(m.visible, func() {
		ui.Column().Label("Skills").Style(stylePopover, s.Width(s.Fill), s.Radius(18), s.Shadow(s.BoxShadow{}), s.Gap(0), s.Margin(0, 0, 4, 0)).Children(func() {
			ui.Dynamic(func() {
				entries := m.entries()
				m.rows = nil
				if len(entries) == 0 {
					menuTitle(m.emptyNote())
					return
				}
				height := float32(8 * skillRowHeight)
				if m.mode.Get() == skillsAdd {
					height = 306
				}
				ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(height)).Children(func() {
					ui.Column().Style(s.Width(s.Fill)).Children(func() { m.list(entries) })
				})
			})
		})
	})
}

func (m *skillMenu) emptyNote() string {
	switch {
	case m.items.Get() == nil:
		return "Loading skills…"
	case m.mode.Get() == skillsPicker:
		return "No skills available for this project"
	default:
		return "No matching skills"
	}
}

func (m *skillMenu) list(entries []menuEntry) {
	group := ""
	for i, entry := range entries {
		if entry.group != group {
			group = entry.group
			ui.Text(group).Style(s.FontSize(13), s.TextColor(colMuted), s.Padding(6, 8, 5, 8))
		}
		m.rows = append(m.rows, m.row(i, entry))
	}
}

const skillRowHeight = 28.5

func (m *skillMenu) row(i int, entry menuEntry) ui.Element {
	chosen := func() bool { return i == m.index.Get() }
	return ui.Row().Label(entry.label).Tooltip(entry.detail).Style(styleMenuItem, s.Height(skillRowHeight), s.Padding(0, 8), s.Gap(7), s.Radius(11),
		s.When(chosen, s.Background(colControl), s.TextColor(colText))).OnClick(func() { m.choose(entry) }).Children(func() {
		iconView(entry.glyph, colSecondary).Style(square(15))
		ui.Text(entry.title).Style(s.FontSize(13), s.SingleLine(true), s.MaxWidth(260), s.NoShrink(true))
		ui.Text(entry.detail).Style(s.FontSize(13), s.TextColor(colMuted), s.SingleLine(true), s.MinWidth(0), s.Grow(1))
		if entry.keys != "" {
			keyPill(entry.keys)
		}
	})
}
