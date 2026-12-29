package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/mcp"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	kindCommand = iota
	kindURL
)

// commandStartSeconds allows a package runner to fetch a server on first use.
const commandStartSeconds = 60

type formRow struct {
	key         int
	name, value *ui.Signal[string]
	fresh       bool
}

type formRows struct {
	items *ui.Signal[[]*formRow]
	next  int
}

func newFormRows() *formRows { return &formRows{items: ui.NewSignalFunc([]*formRow{}, slices.Equal)} }

func (r *formRows) add() {
	r.next++
	r.items.Set(append(slices.Clone(r.items.Peek()), &formRow{key: r.next, name: ui.NewSignal(""), value: ui.NewSignal(""), fresh: true}))
}

func (r *formRows) remove(row *formRow) {
	r.items.Set(slices.DeleteFunc(slices.Clone(r.items.Peek()), func(x *formRow) bool { return x == row }))
}

func (r *formRows) clear() {
	for _, row := range r.items.Peek() {
		row.name.Set("")
		row.value.Set("")
	}
	r.items.Set([]*formRow{})
}

type serverForm struct {
	name, command, url *ui.Signal[string]
	kind               *ui.Signal[int]
	args, env, headers *formRows
}

func newServerForm() *serverForm {
	return &serverForm{
		name: ui.NewSignal(""), command: ui.NewSignal(""), url: ui.NewSignal(""), kind: ui.NewSignal(kindCommand),
		args: newFormRows(), env: newFormRows(), headers: newFormRows(),
	}
}

func (f *serverForm) ready() bool {
	target := f.command
	if f.kind.Get() == kindURL {
		target = f.url
	}
	return strings.TrimSpace(f.name.Get()) != "" && strings.TrimSpace(target.Get()) != ""
}

func (f *serverForm) clear() {
	f.args.clear()
	f.env.clear()
	f.headers.clear()
}

// definition is the file format of what the chosen kind holds, or what is
// wrong with it. The runtime's validation is the authority.
func (f *serverForm) definition() ([]byte, string) {
	out := map[string]any{"name": strings.TrimSpace(f.name.Peek())}
	if f.kind.Peek() == kindURL {
		out["url"] = strings.TrimSpace(f.url.Peek())
		headers, problem := f.headers.pairs("header", strings.ToLower)
		if problem != "" {
			return nil, problem
		}
		if len(headers) > 0 {
			out["headers"] = headers
		}
	} else {
		command := strings.TrimSpace(f.command.Peek())
		if commandLine(command) {
			return nil, "Put arguments in their own rows."
		}
		args := []string{command}
		for _, row := range f.args.items.Peek() {
			if v := row.value.Peek(); v != "" {
				args = append(args, v)
			}
		}
		env, problem := f.env.pairs("variable", func(name string) string { return name })
		if problem != "" {
			return nil, problem
		}
		out["command"], out["start_timeout_seconds"] = args, commandStartSeconds
		if len(env) > 0 {
			out["env"] = env
		}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, "These details could not be encoded."
	}
	if err = mcp.CheckDefinition(raw); err != nil {
		return nil, definitionProblem(err, strings.TrimSpace(f.name.Peek()), strings.TrimSpace(f.command.Peek()))
	}
	return raw, ""
}

// commandLine reports text that is a program followed by its arguments.
func commandLine(command string) bool {
	if filepath.IsAbs(command) || strings.HasPrefix(command, "~/") {
		return false
	}
	first := strings.FieldsFunc(command, unicode.IsSpace)
	return len(first) > 1 && !strings.Contains(first[0], "/")
}

func (r *formRows) pairs(what string, key func(string) string) (map[string]string, string) {
	out, seen := map[string]string{}, map[string]bool{}
	for _, row := range r.items.Peek() {
		name, value := row.name.Peek(), row.value.Peek()
		switch {
		case name == "" && value == "":
			continue
		case name == "":
			return nil, "Give every " + what + " a name."
		case seen[key(name)]:
			return nil, "A " + what + " is listed twice."
		}
		seen[key(name)] = true
		out[name] = value
	}
	return out, ""
}

func definitionProblem(err error, name, command string) string {
	var refused *mcp.DefinitionError
	if !errors.As(err, &refused) {
		return err.Error()
	}
	reason := func(part string) bool { return strings.Contains(refused.Reason, part) }
	switch refused.Field {
	case mcp.FieldName:
		switch {
		case len(name) > 32:
			return "Keep the name to 32 characters or fewer."
		case strings.HasPrefix(name, "-") || strings.HasPrefix(name, "_"):
			return "Start the name with a letter or a digit."
		}
		return "Use only a–z, 0–9, - and _ in the name."
	case mcp.FieldCommand:
		if strings.Contains(command, "/") && !filepath.IsAbs(command) && !strings.HasPrefix(command, "~/") || command == "." || command == ".." || command == "~/" {
			return "Enter a program name or a full path."
		}
		return "The command or its arguments are too long, or there are too many."
	case mcp.FieldURL:
		switch {
		case reason("user name"):
			return "Leave the user name and password out of the address. Send them in a header."
		case reason("fragment"):
			return "Remove the part after # from the address."
		case reason("loopback"):
			return "Use https://. Plain http:// works only for an address on the same machine."
		}
		return "Enter a full address starting with https://."
	case mcp.FieldHeaders:
		switch {
		case reason("sets itself"):
			return "Callosum sets one of these headers itself. Remove it."
		case reason("twice"):
			return "A header is listed twice."
		case reason("not an HTTP header name"):
			return "Header names can’t contain spaces or symbols such as “:”."
		}
		return "A header value is too long or has a line break, or there are too many headers."
	case mcp.FieldEnv:
		return "Use letters, digits and _ in variable names, and keep each value under 4 KB."
	}
	return "That is more than one server can hold."
}

// addProblem words a failed add, or returns "" for the general wording.
func addProblem(err error, name, owner string) string {
	var refusal *client.Error
	switch {
	case errors.Is(err, client.ErrNoMCPDefinitions):
		return owner + " needs a newer Callosum version for this server."
	case errors.Is(err, runtime.ErrIntegrationExists),
		errors.As(err, &refusal) && refusal.Code == wire.CodeManageRefused && refusal.Message == runtime.ErrIntegrationExists.Error():
		return "A server named " + name + " already exists on " + owner + "."
	}
	return ""
}

var (
	styleFormField   = s.Of(styleField, s.Height(32), s.MinWidth(0), s.Padding(0, 10), s.Radius(9), s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(colOutline), s.FontSize(14), s.PlaceholderColor(colFaint), s.Focused(s.BorderColor(colBlue)))
	styleFormLabel   = s.Of(s.FontSize(13), s.LineHeight(18.0/13), s.FontWeight(s.Medium), s.TextColor(colSecondary))
	styleSmallButton = s.Of(square(24), s.Align(s.Center), s.Justify(s.Center), s.Radius(7), s.Cursor(s.CursorPointer), s.Hover(s.Background(colHover)))
)

func (a *app) addServerDialog(l *serverList) {
	ui.DialogBase(l.adding, func(backdrop, panel ui.Element) {
		f := newServerForm()
		op := newAssistantOperation()
		active := true
		ui.OnCleanup(func() {
			active = false
			f.clear()
		})
		type choices struct {
			host string
			kind int
		}
		ui.Watch(func() choices { return choices{l.host.Get(), f.kind.Get()} }, func(_, _ choices) { op.problem.Set("") })
		add := func() {
			if op.busy.Peek() || !f.ready() {
				return
			}
			definition, problem := f.definition()
			if problem != "" {
				op.problem.Set(problem)
				return
			}
			address := l.host.Peek()
			owner, name := a.ownerNow(address), strings.TrimSpace(f.name.Peek())
			request := l.next(address)
			action := assistantAction{
				success: integrationActions[wire.ManageAddIntegration].success, uncertain: uncertainServerChange,
				failed:  func() { l.load(a, address) },
				explain: func(err error) string { return addProblem(err, name, owner) },
			}
			op.perform(a, assistant{Host: address}, action, func(ctx context.Context, store assistantStore) (func(), error) {
				view, err := store.integrations(ctx, wire.ManageAddIntegration, string(definition))
				return func() {
					l.apply(address, request, view)
					if active {
						l.adding.Set(false)
					}
				}, err
			})
		}
		edited := func() { op.problem.Set("") }
		input := func(value *ui.Signal[string], label, placeholder string) *ui.TextInputElement {
			field := ui.TextInput(value)
			field.Placeholder(placeholder).Label(label).Disabled(op.busy).Style(styleFormField)
			field.OnChange(edited).OnSubmit(add)
			return field
		}
		window := ui.Current().Size()
		backdrop.Style(styleDialogScrim, s.PaddingBottom(func() float32 { return min(170, max(20, window.Get().Height-690)) }))
		panel.Label("Add server").Style(stylePopover, styleDialog, s.MaxWidth(460), s.MinHeight(0)).Children(func() {
			ui.Text("Add server").Style(s.FontSize(17), s.LineHeight(24.0/17), s.FontWeight(s.Medium), s.NoShrink(true))
			ui.ScrollView().Style(s.Width(s.Fill), s.MinHeight(0), s.Margin(16, 0, 0, 0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
					formColumn(0, func() {
						ui.Text("Name").Style(styleFormLabel)
						input(f.name, "Server name", "").Style(s.Width(s.Fill)).AutoFocus()
					})
					ui.Row().Style(s.Margin(16, 0, 0, 0), s.Padding(2), s.Radius(9), s.Background(colStrip), s.AlignSelf(s.Start), s.NoShrink(true)).Children(func() {
						kindChoice(f, op)
					})
					ui.Show(func() bool { return f.kind.Get() == kindCommand }, func() {
						formColumn(16, func() {
							ui.Text("Command").Style(styleFormLabel)
							input(f.command, "Server command", "npx").Style(s.Width(s.Fill))
						})
						rowList(f.args, "Arguments", "argument", op, func(row *formRow) {
							focusNew(row, input(row.value, "Argument", "").Style(s.Grow(1)))
						})
						rowList(f.env, "Environment variables", "variable", op, func(row *formRow) {
							focusNew(row, input(row.name, "Variable name", "").Style(s.Width(150), s.NoShrink(true)))
							secret := ui.TextInput(row.value).Password(true)
							secret.Label("Variable value").Disabled(op.busy).Style(styleFormField, s.Grow(1))
							secret.OnChange(edited).OnSubmit(add)
						})
					}, func() {
						formColumn(16, func() {
							ui.Text("URL").Style(styleFormLabel)
							input(f.url, "Server URL", "https://").Style(s.Width(s.Fill))
						})
						rowList(f.headers, "Headers", "header", op, func(row *formRow) {
							focusNew(row, input(row.name, "Header name", "").Style(s.Width(150), s.NoShrink(true)))
							secret := ui.TextInput(row.value).Password(true)
							secret.Label("Header value").Disabled(op.busy).Style(styleFormField, s.Grow(1))
							secret.OnChange(edited).OnSubmit(add)
						})
					})
					ui.Show(func() bool { return len(a.hosts.Get()) > 0 }, func() { a.runsOn(l.host, op) })
					note := func() string {
						if address := l.host.Get(); address != "" {
							return "Everything here, including any passwords or tokens, is sent to " + a.assistantOwner(assistant{Host: address}) + "."
						}
						if f.kind.Get() == kindCommand {
							return "Only add programs you trust."
						}
						return ""
					}
					ui.Show(func() bool { return note() != "" }, func() {
						ui.Text(note).Style(s.FontSize(13), s.LineHeight(18.0/13), s.TextColor(colMuted), s.Margin(12, 0, 0, 0))
					})
				})
			})
			ui.Column().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
				dialogProblem(op.problem)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(8), s.Margin(20, 0, 0, 0)).Children(func() {
					ui.Show(op.busy, func() { ui.Spinner().Style(square(14)) })
					settingButton("Cancel", func() { l.adding.Set(false) }).Disabled(op.busy)
					ready := func() bool { return f.ready() }
					settingButton("Add server", add).Disabled(func() bool { return op.busy.Get() || !ready() }).
						Style(s.When(ready, stylePrimary), s.When(func() bool { return !ready() }, s.TextColor(colMuted), s.Cursor(s.CursorDefault), s.Hover(s.Background(colStrip))))
				})
			})
		})
	})
}

// ownerNow is assistantOwner outside of what follows the host's name.
func (a *app) ownerNow(address string) string {
	if address == "" {
		return "This Mac"
	}
	if h := a.host(address); h != nil {
		return cmp.Or(h.name.Peek(), address)
	}
	return address
}

func formColumn(top float32, content func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Margin(top, 0, 0, 0), s.NoShrink(true)).Children(content)
}

func kindChoice(f *serverForm, op assistantOperation) {
	kinds := ui.SegmentedBase(f.kind)
	kinds.Group.Label("Kind").Style(s.Direction(s.Horizontal))
	kinds.Group.Children(func() {
		for i, label := range []string{"Command", "URL"} {
			chosen := func() bool { return f.kind.Get() == i }
			kinds.Segment().Label(label).Disabled(op.busy).
				Style(s.Height(24), s.Padding(0, 14), s.Align(s.Center), s.Radius(7), s.Cursor(s.CursorPointer),
					s.When(chosen, s.Background(s.LightDark(s.Hex("#FFFFFF"), s.Hex("#353637"))), s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.16)}))).
				Children(func() {
					ui.Text(label).Style(s.FontSize(13), s.When(chosen, s.FontWeight(s.Medium)))
				})
		}
	})
}

func rowList(rows *formRows, title, what string, op assistantOperation, fields func(*formRow)) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Margin(14, 0, 0, 0), s.NoShrink(true)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Align(s.Center), s.Padding(0, 0, 0, 0)).Children(func() {
			ui.Text(title).Style(styleFormLabel, s.Grow(1))
			ui.ButtonBase().Label("Add " + what).Disabled(op.busy).Style(styleSmallButton).OnClick(func() { op.problem.Set(""); rows.add() }).
				Children(func() { iconView(iconPlus, colMuted).Style(square(14)) })
		})
		ui.For(rows.items, func(row *formRow) int { return row.key }, func(row *formRow) {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				fields(row)
				ui.ButtonBase().Label("Remove " + what).Disabled(op.busy).Style(styleSmallButton).OnClick(func() { op.problem.Set(""); rows.remove(row) }).
					Children(func() { iconView(iconClose, colMuted).Style(square(14)) })
			})
		})
	})
}

func focusNew(row *formRow, field ui.Element) {
	if row.fresh {
		row.fresh = false
		field.AutoFocus()
	}
}

func (a *app) runsOn(host *ui.Signal[string], op assistantOperation) {
	title := func(address string) string {
		return a.assistantOwner(assistant{Host: address})
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12), s.Margin(16, 0, 0, 0), s.NoShrink(true)).Children(func() {
		ui.Text("Runs on").Style(styleFormLabel, s.Grow(1))
		choice := ui.SelectBase(host)
		choice.Trigger.Label("Runs on").Disabled(op.busy).Style(s.Height(28), s.Padding(0, 10), s.Gap(7), s.Align(s.Center), s.Radius(9), s.BorderWidth(1), s.BorderColor(colOutline), s.Cursor(s.CursorPointer), s.NoShrink(true))
		choice.Trigger.Children(func() {
			ui.Text(func() string { return title(host.Get()) }).Style(s.FontSize(13), s.SingleLine(true), s.MaxWidth(240))
			iconView(iconChevronDown, colMuted).Style(square(12))
		})
		choice.Popup(func(panel ui.Element) {
			panel.Style(stylePopover, s.Padding(5), s.MinWidth(180))
			addresses := []string{""}
			for _, h := range a.hosts.Peek() {
				addresses = append(addresses, h.address)
			}
			for _, address := range addresses {
				name := a.ownerNow(address)
				choice.Item(address).Label("Run on "+name).Style(styleMenuItem, s.Height(32), s.Focused(s.Background(colControl))).Children(func() {
					ui.Text(name).Style(s.FontSize(14), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					ui.Show(func() bool { return host.Get() == address }, func() { iconView(iconCheck, colLink).Style(square(16)) })
				})
			}
		})
	})
}
