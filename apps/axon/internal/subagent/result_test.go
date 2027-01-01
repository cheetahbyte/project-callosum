package subagent

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRunningResultDirectsCallerToNotification(t *testing.T) {
	got := formatResult(view{id: "active", status: statusRunning, started: time.Now()}, "")
	if !strings.Contains(got, "notification") || strings.Contains(got, "wait: true") {
		t.Fatalf("running result should not suggest an unsupported wait argument: %s", got)
	}
}

func TestWaiterRemainsWithCompletedRun(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	slots := newSlots(1)
	c := &child{id: "child", description: "first run", started: time.Unix(1, 0), toolUses: 1}
	c.begin(slots, false)
	c.background = true
	c.wait()
	joined := c.runState
	c.end(slots, statusPaused, "first result")
	c.begin(slots, false)
	c.started, c.toolUses = time.Unix(2, 0), 2
	successor, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.cancel = cancel
	joined.stop()
	if successor.Err() != nil {
		t.Fatal("old waiter cancelled the successor")
	}
	m := &Manager{}
	final, v := m.awaitForeground(context.Background(), joined)
	if final != "first result" || v.status != statusPaused || v.toolUses != 1 || !v.started.Equal(time.Unix(1, 0)) {
		t.Fatalf("resume replaced joined completion: final=%q view=%+v", final, v)
	}

}
