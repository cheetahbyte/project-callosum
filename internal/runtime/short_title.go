package runtime

import (
	"context"
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

func (rt *Runtime) scheduleTitle(schedule func(func(context.Context)), cfg inference.Config, id, prompt string) {
	excerpt := fmt.Sprintf("%.1000s", prompt)
	schedule(func(parent context.Context) {
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		defer cancel()
		title := inference.ChatTitle(ctx, cfg, excerpt)
		if !validName(title) {
			return
		}
		store, err := rt.openStore(ctx)
		if err != nil {
			return
		}
		defer func() { _ = store.Close() }()
		_ = store.SaveConversationTitle(ctx, id, title)
	})
}
