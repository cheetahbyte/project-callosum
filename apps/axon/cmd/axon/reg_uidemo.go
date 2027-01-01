//go:build uidemo

package main

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func init() {
	commands["uidemo"] = runUIDemo
}

const demoReply = "# Streaming demo\n\n" +
	"This reply is streamed in small fragments. A paragraph is held until it ends, so **emphasis that\n" +
	"spans a line break** and *italic across\nlines* render, while `*args`, 2 * 3, *.go and snake_case_name stay literal.\n\n" +
	"## A list\n\n" +
	"- first item with `inline code`\n" +
	"- second item, long enough to wrap onto a continuation line that is indented under the item text\n" +
	"  continued on a second source line\n" +
	"    - nested item\n" +
	"- [x] done task\n" +
	"- [ ] open task\n" +
	"1. ordered\n" +
	"   - nested bullet under an ordered item\n" +
	"2. items\n\n" +
	"### Third\n#### Fourth\n##### Fifth\n###### Sixth\n\n" +
	"> A block quote with a [link](https://example.com \"title\") and ![an image](pic.png).\n" +
	"> > Nested quote with a list:\n> > - one\n> > - two\n\n" +
	"Entities: &amp; &lt;tag&gt; &quot;quoted&quot;. Bare URL https://example.com/path. ~~Struck~~.  \n" +
	"A hard break above.\n\n" +
	"```go\n" +
	"// main prints a greeting.\n" +
	"func main() {\n" +
	"\tfmt.Println(\"**not bold**\", 42, 3.14)\n" +
	"}\n" +
	"```\n\n" +
	"```python\n" +
	"@decorator\n" +
	"class Greeter(Base):\n" +
	"    def hello(self, name: str = 'x') -> None:\n" +
	"        \"\"\"Say hello.\"\"\"  # comment\n" +
	"        print(f\"hi {name}\", True, None)\n" +
	"```\n\n" +
	"```rust\n" +
	"/// Adds.\n" +
	"fn add<'a>(a: &'a i32, b: u8) -> Option<i32> { println!(\"{}\", a); None }\n" +
	"```\n\n" +
	"```bash\n" +
	"if [ -f \"$HOME/.rc\" ]; then echo \"ok\" && ls -la --color | grep 'x'; fi # c\n" +
	"```\n\n" +
	"```json\n" +
	"{\"name\": \"axon\", \"n\": [1, 2.5, true, null]}\n" +
	"```\n\n" +
	"```ts\n" +
	"export interface User { id: number; name?: string }\n" +
	"const re = /ab+c/gi;\n" +
	"```\n\n" +
	"```sql\n" +
	"SELECT count(*), name FROM users WHERE id = 42 AND n IS NOT NULL; -- c\n" +
	"```\n\n" +
	"```diff\n" +
	"--- a/main.go\n+++ b/main.go\n@@ -1,2 +1,2 @@\n context\n-removed\n+added\n" +
	"```\n\n" +
	"| language | greeting |\n" +
	"|:---|---:|\n" +
	"| English | hello |\n" +
	"| 日本語 | こんにちは |\n" +
	"| emoji | 👋🏽👨‍👩‍👧 |\n\n" +
	"Hostile output is shown, not obeyed: \x1b[2J\x1b]0;pwned\x07\x1b[31m red?\n\n" +
	"日本語の長い段落はスペースなしで折り返されます。日本語の長い段落はスペースなしで折り返されます。\n\n" +
	"---\n" +
	"Done. Type below; `/pick` opens a picker, `/ask` asks questions, `/stream` replays this, `/quit` exits."

func demoFragments() []string {
	var out []string
	s := demoReply
	for i := 0; len(s) > 0; i++ {
		n := min(len(s), 1+(i*7)%9)
		out = append(out, s[:n])
		s = s[n:]
	}
	return out
}

var demoItems = []tui.Item{
	{Label: "apple", Detail: "red or green"},
	{Label: "banana", Detail: "yellow"},
	{Label: "cherry", Detail: "small"},
	{Label: "durian", Detail: "smelly"},
	{Label: "elderberry"},
	{Label: "fig"},
	{Label: "grape", Detail: "bunches"},
	{Label: "honeydew"},
	{Label: "kiwi"},
	{Label: "lemon", Detail: "sour"},
	{Label: "mango"},
	{Label: "梨 (nashi)", Detail: "wide label"},
}

var demoPrompts = []core.Prompt{
	{Header: "Fruit", Question: "Which fruit do you want?", Choices: []core.Choice{
		{Label: "apple", Description: "red or green"}, {Label: "banana", Description: "yellow"}}},
	{Header: "Toppings", Question: "Which toppings, if any?", Multi: true, Choices: []core.Choice{
		{Label: "nuts", Description: "crunchy"}, {Label: "cream", Description: "airy"}, {Label: "honey 🍯", Description: "sticky"}}},
	{Header: "Notes", Question: "Anything else to add?"},
}

func demoAnswer(p core.Prompt, r core.Reply) string {
	if r.Text != "" {
		return "answered " + tui.Sanitize(p.Header) + ": typed " + tui.Sanitize(r.Text)
	}
	var labels []string
	for _, i := range r.Selected {
		label := p.Choices[i].Label
		if n := r.Notes[i]; n != "" {
			label += " — " + tui.Sanitize(n)
		}
		labels = append(labels, label)
	}
	return "answered " + tui.Sanitize(p.Header) + ": " + strings.Join(labels, ", ")
}

func runUIDemo([]string) int {
	t, err := tui.Open(true)
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon uidemo:", err)
		return 1
	}
	defer t.Close()
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer signal.Stop(sigs)

	s := tui.NewScreen(t)
	ed := tui.NewEditor(tui.LoadHistory(""))
	keys := tui.ReadKeys(os.Stdin)
	width := t.Width()
	inner := func() int { return tui.BoxWidth(width, false) }
	md := tui.NewMarkdown(inner())
	var picker *tui.Picker
	var choice *tui.Choice
	// asks is the sequence of questions, at the one shown, with the answers
	// given so far, so that ← and → move between them as the tool does.
	var asks []core.Prompt
	var askAt int
	var replies []*core.Reply
	var stream []string
	var ticker *time.Ticker
	var tick <-chan time.Time

	startStream := func() {
		if ticker != nil {
			ticker.Stop()
		}
		stream = demoFragments()
		ticker = time.NewTicker(25 * time.Millisecond)
		tick = ticker.C
	}
	stopStream := func() {
		ticker.Stop()
		ticker, tick, stream = nil, nil, nil
		s.Commit(md.Flush()...)
	}
	status := func() {
		mode := "idle"
		if tick != nil {
			mode = "streaming"
		}
		_, statusWidth := tui.StatusSpan(width, s.Start())
		s.SetStatus(tui.StatusLine([]tui.Segment{
			{Name: "mode", Text: mode},
			{Name: "size", Text: fmt.Sprintf("%dx%d", width, t.Height())},
			{Name: "help", Text: "/pick /ask /stream /quit, Esc stops the stream"},
		}, statusWidth))
	}
	nextAsk := func() {
		if askAt >= len(asks) {
			choice = nil
			return
		}
		p := asks[askAt]
		p.Prev, p.Back, p.Step, p.Steps = replies[askAt], askAt > 0, askAt+1, len(asks)
		choice = tui.NewChoice(p)
	}
	live := func() {
		s.SetLive(md.Pending())
		switch {
		case choice != nil:
			s.SetMenu(choice)
		case picker != nil:
			s.SetMenu(picker)
		default:
			s.SetMenu(nil)
		}
	}
	prompt := func() {
		var lines []string
		var row, col int
		if picker != nil {
			lines, row, col = tui.FilterBox(picker.Filter(), picker.Placeholder(), inner(), 1)
		} else if choice != nil {
			lines, row, col = choice.PromptBox(inner(), 1)
		} else {
			lines, row, col = ed.RenderBox(inner(), 1)
		}
		s.SetPrompt(lines, row, col)
	}
	quit := func() int { return 0 }

	s.EndStart()
	startStream()
	status()
	prompt()
	for {
		s.Paint()
		select {
		case <-tick:
			if len(stream) == 0 {
				stopStream()
				live()
				status()
				continue
			}
			s.Commit(md.Write(stream[0])...)
			stream = stream[1:]
			live()
		case <-t.Resized():
			width = t.Width()
			md.SetWidth(inner())
			live()
			prompt()
			status()
			s.Invalidate()
		case <-sigs:
			return quit()
		case k, ok := <-keys:
			if !ok {
				return quit()
			}
			if choice != nil {
				reply, done, err := choice.Handle(k)
				if done {
					switch {
					case errors.Is(err, core.ErrBack):
						replies[askAt] = &reply
						askAt--
					case err != nil:
						s.Commit("dismissed")
						askAt = len(asks)
					default:
						replies[askAt] = &reply
						askAt++
						if askAt == len(asks) {
							for i, r := range replies {
								s.Commit(demoAnswer(asks[i], *r))
							}
						}
					}
					nextAsk()
				}
				live()
				prompt()
				continue
			}
			if picker != nil {
				item, done := picker.Handle(k)
				if done {
					picker = nil
					if item != nil {
						s.Commit("picked: " + item.Label)
					}
				}
				prompt()
				live()
				continue
			}
			switch {
			case k.Name == "ctrl+c", k.Name == "ctrl+d" && ed.Text() == "":
				return quit()
			case k.Name == "esc" && tick != nil:
				stopStream()
				live()
				status()
				continue
			}
			text, ok := ed.Handle(k)
			if ok {
				switch strings.TrimSpace(text) {
				case "/quit":
					return quit()
				case "/pick":
					picker = tui.NewPicker("pick a fruit", demoItems)
				case "/ask":
					asks, askAt = demoPrompts, 0
					replies = make([]*core.Reply, len(asks))
					nextAsk()
				case "/stream":
					md = tui.NewMarkdown(inner())
					startStream()
					status()
				default:
					for i, line := range strings.Split(text, "\n") {
						mark := "> "
						if i > 0 {
							mark = "  "
						}
						s.Commit(mark + tui.Sanitize(line))
					}
				}
			}
			prompt()
			live()
		}
	}
}
