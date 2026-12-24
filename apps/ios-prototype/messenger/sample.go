package messenger

type sample struct {
	Assistants []assistant `json:"assistants"`
	Chats      []chat      `json:"chats"`
}

type assistant struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

type chat struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Project   string    `json:"project"`
	Assistant string    `json:"assistant"`
	State     string    `json:"state"`
	Status    string    `json:"status"`
	Preview   string    `json:"preview"`
	Messages  []message `json:"messages"`
	Question  *question `json:"question,omitempty"`
}

type message struct {
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	Detail string `json:"detail"`
	Chat   string `json:"chat"`
}

type question struct {
	Text    string   `json:"text"`
	Options []option `json:"options"`
}

type option struct {
	Label  string `json:"label"`
	Reason string `json:"reason"`
	Step   string `json:"step"`
	Reply  string `json:"reply"`
}

const (
	dated   = "date"
	mine    = "mine"
	reply   = "reply"
	work    = "work"
	note    = "note"
	failure = "failure"
)

var sampleData = sample{
	Assistants: []assistant{
		{ID: "ada", Name: "Ada", Color: "#D2500C"},
		{ID: "moss", Name: "Moss", Color: "#2A8C61"},
		{ID: "pixel", Name: "Pixel", Color: "#7C6CF0"},
	},
	Chats: []chat{
		{
			ID: "ada", Title: "Ada", Assistant: "ada", State: "waiting", Status: "Needs an answer", Preview: "Merge it into main?",
			Messages: []message{
				{Kind: dated, Text: "Today 09:02"},
				{Kind: mine, Text: "The sidebar looks cramped. Can you fix the spacing?"},
				{Kind: reply, Text: "On it. I’ll do that in its own branch."},
				{Kind: work, Text: "Sidebar spacing", Detail: "project-callosum", Chat: "sidebar"},
				{Kind: reply, Text: "Done. Rows have more room now, and projects line up with recent chats."},
			},
			Question: &question{
				Text: "The tests pass. What should I do with the branch?",
				Options: []option{
					{Label: "Merge it into main", Reason: "Small change, no conflicts", Step: "Merging into main", Reply: "Merged. The new spacing is on main."},
					{Label: "Leave it for my review", Step: "Pushing the branch", Reply: "Okay, the branch is ready when you are."},
				},
			},
		},
		{
			ID: "moss", Title: "Moss", Assistant: "moss", State: "working", Status: "Working, 4 min",
			Messages: []message{
				{Kind: dated, Text: "Today 09:17"},
				{Kind: mine, Text: "Why is discovery so slow on the first launch?"},
				{Kind: reply, Text: "It looks up every host one after the other. I’m measuring what happens when they run together."},
				{Kind: work, Text: "Slow discovery", Detail: "soma", Chat: "discovery"},
			},
		},
		{
			ID: "pixel", Title: "Pixel", Assistant: "pixel", State: "idle", Status: "Yesterday",
			Messages: []message{
				{Kind: dated, Text: "Yesterday 18:40"},
				{Kind: mine, Text: "Put my next appointment on the clock."},
				{Kind: reply, Text: "It’s up. The clock shows the title and the minutes left, and goes back to the time afterwards."},
			},
		},
		{
			ID: "pairing", Title: "Host pairing", Project: "project-callosum", State: "waiting", Status: "09:21",
			Preview: "How long should a code stay valid?",
			Messages: []message{
				{Kind: dated, Text: "Today 09:12"},
				{Kind: mine, Text: "Let me pair a second Mac with a short code."},
				{Kind: note, Text: "Working for 9m"},
				{Kind: reply, Text: "Pairing works between two test hosts. One decision is left before I write the last tests."},
			},
			Question: &question{
				Text: "How long should a pairing code stay valid?",
				Options: []option{
					{Label: "Five minutes", Reason: "Enough to walk to the other Mac", Step: "Writing the expiry tests", Reply: "Codes now expire after five minutes, and an expired one says so."},
					{Label: "Until it is used", Step: "Writing the reuse tests", Reply: "Codes now work once and never expire on their own."},
				},
			},
		},
		{
			ID: "sidebar", Title: "Sidebar spacing", Project: "project-callosum", Assistant: "ada", State: "done", Status: "09:14",
			Preview: "More room between rows. Tests pass.",
			Messages: []message{
				{Kind: dated, Text: "Today 09:03"},
				{Kind: mine, Text: "Give the sidebar rows more room and line up projects with recent chats."},
				{Kind: reply, Text: "More room between rows, and both lists share one left edge. Tests pass."},
			},
		},
		{
			ID: "restart", Title: "Runtime restart", Project: "project-callosum", State: "done", Status: "Yesterday",
			Preview: "Active jobs now survive a restart.",
			Messages: []message{
				{Kind: dated, Text: "Yesterday 20:07"},
				{Kind: mine, Text: "Do active jobs survive a restart?"},
				{Kind: note, Text: "Worked for 48s"},
				{Kind: reply, Text: "They do now. Saved jobs load before the first chat opens, so a restart picks up where it stopped."},
			},
		},
		{
			ID: "discovery", Title: "Slow discovery", Project: "soma", Assistant: "moss", State: "working", Status: "Now",
			Preview: "Timing ten launches",
			Messages: []message{
				{Kind: dated, Text: "Today 09:18"},
				{Kind: mine, Text: "Measure host discovery on first launch, one by one and all at once."},
			},
		},
		{
			ID: "limits", Title: "Usage limits", Project: "soma", State: "working", Status: "Now",
			Preview: "Editing limits.go",
			Messages: []message{
				{Kind: dated, Text: "Today 09:20"},
				{Kind: mine, Text: "Warn me before a provider hits its weekly limit."},
			},
		},
		{
			ID: "catalog", Title: "Model catalog cache", Project: "soma", State: "failed", Status: "08:47",
			Preview: "The provider refused the request.",
			Messages: []message{
				{Kind: dated, Text: "Today 08:45"},
				{Kind: mine, Text: "Cache the model catalog so the picker opens right away."},
				{Kind: note, Text: "Failed after 2m 10s"},
				{Kind: failure, Text: "The provider refused the request. Its usage limit is reached until 11:00."},
			},
		},
		{
			ID: "tokens", Title: "Token refresh", Project: "soma", State: "done", Status: "Monday",
			Preview: "Tokens renew a minute before they expire.",
			Messages: []message{
				{Kind: dated, Text: "Monday 11:26"},
				{Kind: mine, Text: "I keep getting signed out."},
				{Kind: note, Text: "Worked for 3m 5s"},
				{Kind: reply, Text: "Fixed. Tokens renew a minute before they expire instead of after the first refusal."},
			},
		},
	},
}
