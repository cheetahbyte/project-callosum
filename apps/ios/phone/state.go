package phone

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// Phase says what the app can show.
type Phase string

// Phases of the connection to the paired host.
const (
	Unpaired   Phase = "unpaired"
	Connecting Phase = "connecting"
	Ready      Phase = "ready"
	Offline    Phase = "offline"
	Refused    Phase = "refused" // the host no longer accepts this phone
)

// ChatState groups chats by what they need from the user.
type ChatState string

// Chat states.
const (
	Idle    ChatState = "idle" // an assistant with nothing to do
	Waiting ChatState = "waiting"
	Working ChatState = "working"
	Failed  ChatState = "failed"
	Done    ChatState = "done"
)

// State is everything the interface shows. The interface keeps none of its own
// beyond drafts and navigation.
type State struct {
	Phase      Phase                   `json:"phase"`
	Host       string                  `json:"host"`
	Problem    string                  `json:"problem"`
	Outdated   bool                    `json:"outdated"` // the host cannot serve project chats and questions
	Looks      map[string]Look         `json:"looks"`    // by assistant
	Assistants []runtime.AssistantItem `json:"assistants"`
	Chats      []Chat                  `json:"chats"`
	Open       *OpenChat               `json:"open,omitempty"`
}

// Chat is one row: the main chat of an assistant, or a project chat.
type Chat struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Project   string    `json:"project"`
	Assistant string    `json:"assistant"`
	State     ChatState `json:"state"`
	Preview   string    `json:"preview"`
	Updated   time.Time `json:"updated"`
}

// OpenChat is the chat on screen.
type OpenChat struct {
	ID        string     `json:"id"`
	Loading   bool       `json:"loading"`
	Messages  []Message  `json:"messages"`
	Working   bool       `json:"working"`
	Stopping  bool       `json:"stopping"`
	Activity  string     `json:"activity"`
	Questions []Question `json:"questions"`
	CanSend   bool       `json:"can_send"`
	Problem   string     `json:"problem"`
	Unsent    string     `json:"unsent"` // a refused message, to return to the composer
}

// Question waits for the user in the open chat.
type Question struct {
	runtime.UserQuestion
	Sending bool   `json:"sending"`
	Problem string `json:"problem"`
}

// Kinds of messages.
const (
	kindDate    = "date"
	kindMine    = "mine"
	kindReply   = "reply"
	kindWork    = "work"
	kindNote    = "note"
	kindFailure = "failure"
)

// Message is one element of a transcript. Its ID is stable while a reply grows.
type Message struct {
	ID     string    `json:"id"`
	Kind   string    `json:"kind"`
	Text   string    `json:"text"`
	Detail string    `json:"detail"`
	Chat   string    `json:"chat"` // what a work message opens
	State  ChatState `json:"state"`
	At     time.Time `json:"at,omitzero"`
}

const datePause = time.Hour

// transcript lays out saved turns. In an assistant's chat each update is a
// message of its own; a project chat shows the final answer under its time.
func transcript(turns []runtime.TurnItem, assistant bool) []Message {
	out := []Message{}
	var previous time.Time
	for _, t := range turns {
		if !t.StartedAt.IsZero() {
			if previous.IsZero() || t.StartedAt.Sub(previous) >= datePause {
				out = append(out, Message{ID: t.RunID + "/date", Kind: kindDate, At: t.StartedAt})
			}
			previous = t.StartedAt
		}
		if t.Prompt != "" && !t.ProjectSessionReply {
			out = append(out, Message{ID: t.RunID + "/prompt", Kind: kindMine, Text: t.Prompt, Detail: fileNames(t.Attachments)})
		}
		for i, s := range t.Steering {
			out = append(out, Message{ID: fmt.Sprintf("%s/steer/%d", t.RunID, i), Kind: kindMine, Text: s.Content})
		}
		note := outcomeNote(t, assistant)
		if note != "" {
			out = append(out, Message{ID: t.RunID + "/note", Kind: kindNote, Text: note, State: turnState(t.Outcome)})
		}
		out = append(out, replies(t.RunID, t.Answer, t.CommentaryEnds, assistant)...)
		for _, w := range t.ProjectWork {
			out = append(out, Message{ID: t.RunID + "/work/" + w.RunID, Kind: kindWork, Text: w.ProjectName, Detail: workLabel(w.Outcome), Chat: w.ConversationID, State: turnState(w.Outcome)})
		}
	}
	return out
}

func replies(run, text string, ends []int, assistant bool) []Message {
	var out []Message
	add := func(start, end int) {
		if part := strings.TrimSpace(text[start:end]); part != "" {
			out = append(out, Message{ID: fmt.Sprintf("%s/reply/%d", run, start), Kind: kindReply, Text: part})
		}
	}
	start := 0
	for _, end := range ends {
		if end <= start || end >= len(text) || !utf8.RuneStart(text[end]) {
			continue
		}
		if assistant {
			add(start, end)
		}
		start = end
	}
	add(start, len(text))
	return out
}

func fileNames(files []runtime.AttachmentItem) string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Name
	}
	return strings.Join(names, ", ")
}

func outcomeNote(t runtime.TurnItem, assistant bool) string {
	after := ""
	if t.ElapsedMS != nil {
		after = duration(time.Duration(*t.ElapsedMS) * time.Millisecond)
	}
	var word string
	switch t.Outcome {
	case runtime.OutcomeUnfinished:
		return ""
	case "completed":
		if assistant || after == "" {
			return ""
		}
		return "Worked for " + after
	case "cancelled", "stopped":
		word = "Stopped"
	case "incomplete":
		word = "Ended early"
	default:
		word = "Failed"
	}
	if after == "" {
		return word
	}
	return word + " after " + after
}

func duration(d time.Duration) string {
	total := max(int(d.Round(time.Second)/time.Second), 0)
	switch {
	case total < 60:
		return fmt.Sprintf("%ds", total)
	case total < 3600:
		return fmt.Sprintf("%dm %ds", total/60, total%60)
	default:
		return fmt.Sprintf("%dh %dm", total/3600, total%3600/60)
	}
}

func workLabel(outcome string) string {
	switch turnState(outcome) {
	case Working:
		return "Working"
	case Failed:
		return "Failed"
	default:
		if outcome == "cancelled" || outcome == "stopped" {
			return "Stopped"
		}
		return "Done"
	}
}

func turnState(outcome string) ChatState {
	switch outcome {
	case runtime.OutcomeUnfinished, "running":
		return Working
	case "completed", "cancelled", "stopped", "":
		return Done
	default:
		return Failed
	}
}

func toolLabel(tool string) string {
	switch tool {
	case "shell":
		return "Running a command"
	case "read":
		return "Reading files"
	case "write", "edit":
		return "Editing files"
	case "list", "find", "grep":
		return "Searching"
	case "ask_user":
		return "Waiting for your answer"
	default:
		return "Using " + strings.ReplaceAll(tool, "_", " ")
	}
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.Trim(line, "#*_` ")
}

// questionFor is the question shown in a chat: its own, or one of work it
// started.
func questionsOf(all []runtime.UserQuestion, conversation string) []runtime.UserQuestion {
	if conversation == "" {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(all), func(q runtime.UserQuestion) bool {
		return q.ConversationID != conversation && q.CodingConversationID != conversation
	})
}

func byAttention(a, b Chat) int {
	return cmp.Or(b.Updated.Compare(a.Updated), cmp.Compare(a.ID, b.ID))
}
