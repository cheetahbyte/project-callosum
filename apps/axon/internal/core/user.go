package core

import (
	"context"
	"errors"
)

// Choice is one answer option in a prompt.
type Choice struct {
	Label       string
	Description string
}

// Prompt is a question with optional choices to show the user.
type Prompt struct {
	Header   string // short title, at most 16 characters
	Question string
	Choices  []Choice // empty: a free-text answer only
	Multi    bool
	Back     bool   // a previous question exists; the user may return ErrBack
	Prev     *Reply // the answer given before, restored when the user returns to this question
	Step     int    // 1-based position in a sequence of Steps questions; 0 when not part of one
	Steps    int
}

// Reply is the user's answer to a Prompt.
type Reply struct {
	Selected []int          // indexes into Choices, ascending
	Text     string         // a typed answer; Selected is empty when Text is set, except in the draft returned with ErrBack
	Notes    map[int]string // notes the user added to selected choices, by index; nil when none
}

// ErrDismissed means the user dismissed the prompt without answering.
var ErrDismissed = errors.New("dismissed by the user")

// ErrBack means the user asked to return to the previous question of a
// sequence. Only a Prompt with Back set can end with it. The Reply returned
// with it is a draft: what the user picked, typed and noted so far, to pass
// back as Prev when they return.
var ErrBack = errors.New("back to the previous question")

// User answers prompts shown to the user.
type User interface {
	// Ask blocks until the user answers, dismisses (ErrDismissed), or ctx ends (ctx.Err()).
	Ask(ctx context.Context, p Prompt) (Reply, error)
}
