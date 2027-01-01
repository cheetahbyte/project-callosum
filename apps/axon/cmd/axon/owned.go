package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

// A terminal that hosts its session in this process stops the session only
// on an explicit request: a confirmed quit or SIGTERM. Every other way of
// leaving it, such as /detach, a switch, a lost terminal, or a takeover,
// releases it: the runtime ends by itself once it has no client and no work,
// and until then this process keeps serving it. The shell gets the terminal
// back when the process exits, so it waits for that, and says so.

// inProcess reports whether the session's runtime ends with this process.
func (a *attachUI) inProcess() bool { return a.target.direct || a.owned != nil }

// workParts names each kind of running work, such as "2 background commands".
func workParts(w terminalapi.Work) []string {
	var parts []string
	if w.Running {
		parts = append(parts, "the current run")
	}
	if w.Jobs != 0 {
		parts = append(parts, plural(w.Jobs, "background command", "background commands"))
	}
	if w.Agents != 0 {
		parts = append(parts, plural(w.Agents, "agent", "agents"))
	}
	return parts
}

// joinList joins parts as "a, b and c".
func joinList(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// workText names running work for a notice, such as "the current run and
// 2 background commands".
func workText(w terminalapi.Work) string { return joinList(workParts(w)) }

// useText names what keeps a session alive: its work and its other clients.
func useText(w terminalapi.Work, peers int) string {
	parts := workParts(w)
	if peers != 0 {
		parts = append(parts, plural(peers, "other client", "other clients"))
	}
	return joinList(parts)
}

// quitText says what quitting would do beyond closing this terminal, or "".
func quitText(w terminalapi.Work, peers int) string {
	var parts []string
	if s := workText(w); s != "" {
		parts = append(parts, "stops "+s)
	}
	if peers != 0 {
		parts = append(parts, "ends the session for "+plural(peers, "other client", "other clients"))
	}
	return strings.Join(parts, " and ")
}

// ownedWork is the work of the runtime this process hosts, or none.
func (a *attachUI) ownedWork() terminalapi.Work {
	if a.owned == nil {
		return terminalapi.Work{}
	}
	w := a.owned.Work()
	if a.running {
		w.Running = true
	}
	return w
}

// ownedPeers counts the other clients of the runtime this process hosts.
func (a *attachUI) ownedPeers() int {
	if a.owned == nil {
		return 0
	}
	return a.owned.Peers(a.clientID)
}

// refuseBusy tells why action must wait and reports whether it must: work
// the session runs here would be left without a terminal to show it.
func (a *attachUI) refuseBusy(action string) bool {
	w := a.ownedWork()
	if !w.Busy() {
		return false
	}
	a.notice(tui.StyleDim, fmt.Sprintf("Wait for %s to finish before %s.", workText(w), action))
	return true
}

// requestQuit leaves the session. Quitting stops a session this process
// hosts. When that would stop work or end the session for other clients,
// the first request only says so; the next one stops it.
func (a *attachUI) requestQuit() {
	if !a.confirmUnsent() {
		return
	}
	if !a.quitArmed {
		if text := quitText(a.ownedWork(), a.ownedPeers()); text != "" {
			a.quitArmed = true
			a.notice(tui.StyleWarn, "Quitting "+text+". Quit again to confirm, or /detach to keep the session running.")
			return
		}
	}
	a.userQuit, a.quitting = true, true
	a.stopOwned = a.quitArmed
}

// cmdDetach returns the terminal to the shell and keeps the session. A
// session this process hosts can leave only once its work has finished;
// until then the terminal stays and says so, and /detach again cancels.
// Other clients keep it hosted after the terminal left.
func (a *attachUI) cmdDetach(string) {
	if !a.confirmUnsent() {
		return
	}
	if a.owned == nil {
		a.quitting = true
		return
	}
	if a.detaching {
		a.detaching = false
		a.notice(tui.StyleDim, "Detach cancelled.")
		return
	}
	if w := a.ownedWork(); w.Busy() {
		a.detaching = true
		a.notice(tui.StyleDim, fmt.Sprintf("Detaching when %s finishes. /detach again cancels.", workText(w)))
		return
	}
	a.quitting = true
}

// detachIfSettled completes a pending detach once the runtime's work ended.
// Settlement, job exits, and agent ends all reach the terminal as
// notifications, so checking after each one needs no timer.
func (a *attachUI) detachIfSettled() {
	if a.detaching && !a.ownedWork().Busy() {
		a.detaching = false
		a.quitting = true
	}
}

// rejoinOwned reconnects the terminal to this process's runtime after the
// runtime dropped its connection, as it does for a terminal that stopped
// reading. It reports false when the runtime itself ended.
func (a *attachUI) rejoinOwned() bool {
	if a.owned == nil {
		return false
	}
	select {
	case <-a.owned.Done():
		return false
	default:
	}
	a.switchTo = &hostedSwitch{id: a.state.SessionID, rejoin: true}
	return true
}

// releaseOwned lets go of the runtime this process hosts, which must have
// lost this terminal's client already: it stops the runtime after a
// confirmed quit and releases it otherwise. It returns the runtime while it
// still serves, and a line for the user, or "".
func (a *attachUI) releaseOwned() (sessionHost, string) {
	rt := a.owned
	if rt == nil {
		return nil, ""
	}
	if a.stopOwned {
		_ = rt.Stop()
	} else {
		rt.Release()
	}
	select {
	case <-rt.Done():
		if id := a.savedID(); id != "" {
			return nil, "Resume with: axon --resume " + id
		}
		return nil, ""
	default:
	}
	// The terminal's client may not have left yet; count it out.
	if use := useText(rt.Work(), rt.Peers(a.clientID)); use != "" {
		return rt, fmt.Sprintf("session %s continues in this process for %s.", a.state.SessionID, use)
	}
	return rt, ""
}

// serveReleased keeps serving released runtimes after the terminal left,
// until each one ends by itself. A lost terminal (SIGHUP) changes nothing.
// SIGTERM stops them. A first Ctrl+C says what a second one would stop, so
// a session other clients use never ends by one keystroke.
func serveReleased(rts []sessionHost, sigs <-chan os.Signal, out io.Writer) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	live := rts[:0:0]
	for _, rt := range rts {
		select {
		case <-rt.Done():
		default:
			live = append(live, rt)
		}
	}
	if len(live) == 0 {
		return
	}
	_, _ = fmt.Fprintln(out, "axon: the shell returns once the session ends. Ctrl+C twice stops it now; axon --separate-host would return at once.")
	armed := false
	for _, rt := range live {
		for waiting := true; waiting; {
			select {
			case <-rt.Done():
				waiting = false
			case sig := <-sigs:
				if sig == syscall.SIGHUP {
					continue
				}
				if sig == syscall.SIGINT && !armed {
					armed = true
					_, _ = fmt.Fprintln(out, "axon: Ctrl+C again "+heldText(live)+".")
					continue
				}
				for _, r := range live {
					_ = r.Stop()
				}
				return
			}
		}
	}
}

// heldText says what stopping the released runtimes would do.
func heldText(rts []sessionHost) string {
	var w terminalapi.Work
	peers := 0
	for _, rt := range rts {
		rw := rt.Work()
		w.Running = w.Running || rw.Running
		w.Jobs += rw.Jobs
		w.Agents += rw.Agents
		peers += rt.Peers("")
	}
	if text := quitText(w, peers); text != "" {
		return text
	}
	return "stops the session"
}
