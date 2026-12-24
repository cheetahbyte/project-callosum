package runtime_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestSteeringReachesAnAssistantsMainChat(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	assistant, err := rt.CreateAssistant(t.Context(), "callo")
	if err != nil {
		t.Fatal(err)
	}
	asked, steered := make(chan struct{}), make(chan struct{})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			close(asked)
			<-steered
			return calls(callBlock("l1", "list", `{"path":"."}`))
		}
		return answer("Done")
	})
	accepted := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		_, chatErr := rt.AssistantChat(deadline(t), assistant.ID, "Look around", runtime.AgentRunOptions{Model: gateway.model(), Observe: func(e runtime.Event) {
			if e.Accepted != nil {
				select {
				case accepted <- e.Accepted.RunID:
				default:
				}
			}
		}})
		done <- chatErr
	}()
	<-asked
	run := <-accepted
	_, err = rt.Steer(t.Context(), run, "Be brief", "steer-1")
	close(steered)
	if err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(allText(gateway.requests()[1]), "Be brief") {
		t.Error("the model never got the message")
	}
	view, err := rt.ReadAssistantChat(t.Context(), assistant.ID)
	if err != nil || len(view.Turns) != 1 || len(view.Turns[0].Steering) != 1 || view.Turns[0].Outcome != string(inference.OutcomeCompleted) {
		t.Fatalf("saved chat %+v, %v", view, err)
	}
	if _, err = rt.Steer(t.Context(), run, "Too late", "steer-2"); err == nil || errors.Is(err, runtime.ErrRunNotFound) {
		t.Errorf("an ended chat took steering: %v", err)
	}
}
