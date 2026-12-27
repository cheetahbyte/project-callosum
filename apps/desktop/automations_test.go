package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const failedBuilds = "Investigate failed builds"

var webhookCI = runtime.WebhookSource{Name: "ci", Secret: []byte("a-test-secret-of-32-bytes-length")}

func (f *fixture) responsibility() runtime.Responsibility {
	f.t.Helper()
	r, err := f.back.runtime(f.project).Assign(f.t.Context(), f.assistant(), failedBuilds)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *fixture) rule(responsibility, subject string) {
	f.t.Helper()
	_, err := f.back.runtime(f.project).AddEventRule(f.t.Context(), responsibility, runtime.EventRuleOptions{Sources: []string{"ci"}, Kind: runtime.EventBuildFailed, Subject: subject})
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) rules() []runtime.EventRule {
	f.t.Helper()
	rules, err := f.back.runtime(f.project).EventRules(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	return rules
}

func (f *fixture) fails(key, subject string) runtime.EventDelivery {
	f.t.Helper()
	d, err := f.deliver(key, subject)
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

func (f *fixture) deliver(key, subject string) (runtime.EventDelivery, error) {
	body, err := json.Marshal(map[string]string{"kind": runtime.EventBuildFailed, "subject": subject, "key": key, "summary": "3 tests failed in " + key, "link": "https://ci.example/" + key})
	if err != nil {
		return runtime.EventDelivery{}, err
	}
	at := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, webhookCI.Secret)
	_, _ = mac.Write([]byte(at + "."))
	_, _ = mac.Write(body)
	got, err := f.back.runtime(f.project).DeliverWebhook(f.t.Context(), webhookCI, runtime.WebhookRequest{Timestamp: at, Signature: hex.EncodeToString(mac.Sum(nil)), Body: body}, runtime.EventOptions{})
	if err != nil || len(got) != 1 {
		return runtime.EventDelivery{}, fmt.Errorf("delivered %+v: %w", got, err)
	}
	return got[0], nil
}

func (w *window) automations() {
	w.t.Helper()
	w.click("Open Automations")
	w.until("the automations", func() bool {
		p := w.app.current.Peek().automations
		return p != nil && p.known.Peek() && !p.loading.Peek()
	})
}

func (w *window) hides(text string) {
	w.t.Helper()
	w.until("end of "+text, func() bool { return !w.HasText(text) })
}

func TestAutomationRuleIsAddedAndRemovedInTheApp(t *testing.T) {
	f := newFixture(t)
	r := f.responsibility()
	w := f.open()
	w.automations()
	w.shows("No rules yet")
	w.click("New rule")
	w.shows("callo · " + failedBuilds)
	w.click("Other webhooks")
	w.Type("nightly, buildkite")
	w.click("Branch or job")
	w.Type("main")
	w.snapshot("automations-new-rule")
	w.click("Add rule")
	w.shows("When a build fails on main")
	rules := f.rules()
	if len(rules) != 1 || rules[0].ResponsibilityID != r.ID || rules[0].Subject != "main" || !slices.Equal(rules[0].Sources, []string{"buildkite", "ci", "job", "nightly"}) {
		t.Fatalf("saved rules: %+v", rules)
	}
	w.Close()

	again := f.open()
	again.automations()
	again.shows("When a build fails on main")
	again.click("Actions for When a build fails on main")
	again.click("Remove rule")
	again.shows("No rules yet")
	if left := f.rules(); len(left) != 0 {
		t.Errorf("rules after removal: %+v", left)
	}
}

func TestFailedBuildLinksToItsSavedInvestigationAndBack(t *testing.T) {
	f := newFixture(t)
	f.rule(f.responsibility().ID, "")
	d := f.fails("build-7", "main")
	turns := len(f.soma.Turns())

	for range 2 {
		w := f.open()
		w.automations()
		w.shows("Investigated by callo")
		w.click("Build failed on main, Investigated by callo")
		w.shows("3 tests failed in build-7")
		w.snapshot("automations")
		w.click("Open investigation of Build failed on main")
		c := w.showsChat(d.ConversationID)
		w.shows("Hello ada.")
		w.shows("3 tests failed in build-7")
		w.snapshot("automations-investigation")
		if c.workspace != f.project {
			t.Errorf("opened in %s", c.workspace)
		}
		for _, text := range w.Texts() {
			for _, id := range []string{d.RunID, d.ConversationID, d.ResponsibilityID, d.TriggerID, d.RuleID} {
				if strings.Contains(text, id) {
					t.Errorf("an internal ID is shown: %q", text)
				}
			}
		}
		w.click("Show event in Automations")
		w.shows("Recent events")
		w.shows("Open investigation of Build failed on main")
		w.Close()
	}
	if n := len(f.soma.Turns()); n != turns {
		t.Errorf("reading sent %d model requests", n-turns)
	}
}

func TestInvestigationIsNamedAfterItsEventInTheSidebarAndToday(t *testing.T) {
	f := newFixture(t)
	f.rule(f.responsibility().ID, "")
	d := f.fails("build-9", "main")
	w := f.open()
	w.records(todayName)
	w.click("Build failed on main, Done")
	w.showsChat(d.ConversationID)
	w.shows("3 tests failed in build-9")
	if w.HasText(untitledChat) {
		t.Errorf("an investigation has no name: %q", w.Texts())
	}
}

func TestInvestigationIsFollowedWithoutTheUser(t *testing.T) {
	f := newFixture(t)
	f.rule(f.responsibility().ID, "")
	w := f.open()
	w.automations()
	w.shows("No events yet")
	release := f.hold()
	delivered := make(chan runtime.EventDelivery, 1)
	go func() {
		d, err := f.deliver("build-8", "main")
		if err != nil {
			t.Error(err)
		}
		delivered <- d
	}()
	tick := func(text string) {
		w.until(text, func() bool { w.Advance(time.Second); return w.HasText(text) })
	}
	tick("callo is investigating")
	w.click("Build failed on main, callo is investigating")
	w.click("Open investigation of Build failed on main")
	w.shows("Working for")
	release()
	d := <-delivered
	tick("Hello ada.")
	w.showsChat(d.ConversationID)
	w.shows("Worked for")
	w.automations()
	tick("Investigated by callo")
}

func TestAutomationsSayWhyAnEventStartedNothing(t *testing.T) {
	f := newFixture(t)
	r := f.responsibility()
	f.rule(r.ID, "main")
	f.fails("one", "main")
	f.fails("one", "main")
	f.fails("two", "feature")
	if _, err := f.back.runtime(f.project).EndResponsibility(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
	f.fails("three", "main")
	w := f.open()
	w.automations()
	for _, text := range []string{
		"Build failed on main, Investigated by callo", "Build failed on main, Repeated, already investigated", "Build failed on feature, No rule matched",
		"Build failed on main, Not started, the responsibility ended", "Starts nothing: the responsibility ended",
	} {
		w.shows(text)
	}
	w.click("New rule")
	w.shows("No active responsibilities")
}

func TestRefusedRuleKeepsTheForm(t *testing.T) {
	f := newFixture(t)
	f.responsibility()
	w := f.open()
	w.automations()
	w.click("New rule")
	w.click("CI webhook")
	w.click("Build jobs")
	w.click("Branch or job")
	w.Type("main")
	w.click("Add rule")
	w.shows("Choose at least one source")
	if rules := f.rules(); len(rules) != 0 {
		t.Fatalf("saved %+v", rules)
	}
	w.click("CI webhook")
	w.click("Add rule")
	w.shows("When a build fails on main")
	w.hides("Branch or job")
}

func TestAutomationsKeepTheirListWhenAReadFails(t *testing.T) {
	f := newFixture(t)
	f.rule(f.responsibility().ID, "")
	w := f.open()
	w.automations()
	w.shows("When a build fails")
	database := filepath.Join(f.home, "history.db")
	if err := os.Chmod(database, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(database, 0o600) })
	w.app.refresh()
	w.shows("Could not read automations")
	w.shows("When a build fails")
	if err := os.Chmod(database, 0o600); err != nil {
		t.Fatal(err)
	}
	w.until("the recovered list", func() bool { w.Advance(recordRetry); return !w.HasText("Could not read automations") })
}
