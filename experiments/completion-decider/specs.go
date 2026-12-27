package main

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

// revision pins the Callosum specs and tests the cases are read from.
const revision = "bd8a336"

//go:embed testdata/checks.txt
var checks string

const (
	full     = "full"
	unproven = "unproven"
	partial  = "partial"
	natural  = "natural"
)

// proof names one acceptance case by a phrase of its line in the spec, and
// the tests that prove it. Shared marks a case other tests also touch: it is
// asked about but never scored as unmet.
type proof struct {
	phrase string
	lead   string // the subject, where the spec only gives it in the test name
	tests  []string
	alone  []string // tests that can each be hidden to leave the case half proven
	shared bool
	// outdated marks a case the spec ticks although its test no longer proves
	// all of it, found by reading the code after DeepSeek disputed it.
	outdated bool
}

type spec struct {
	id, path string
	files    []string
	proofs   []proof
}

var specSet = []spec{
	{"0021", "docs/specs/0021-assistants.md", []string{"internal/runtime/assistants_test.go", "internal/history/migration_test.go"}, []proof{
		{phrase: "**Restart.**", tests: []string{"TestAssistantSurvivesRestartAndItsTriggerIsOneAttributableRun"}},
		{phrase: "**Ordinary run.**", tests: []string{"TestTriggeredRunIsAnOrdinaryAgentRunInSharedHistory"}},
		{phrase: "**Ending.**", tests: []string{"TestEndedResponsibilityRefusesTriggerBeforeAnythingIsRecordedOrSent"}, outdated: true},
		{phrase: "**Failure and recovery.**", tests: []string{"TestFailedTriggeredRunIsInspectableAndNotRerun", "TestCrashedTriggeredRunIsShownInterruptedAndNotRerun"}, alone: []string{"TestFailedTriggeredRunIsInspectableAndNotRerun", "TestCrashedTriggeredRunIsShownInterruptedAndNotRerun"}},
		{phrase: "**Storage.**", tests: []string{"TestVersionTenStoreUpgradesToAssistantsWithHistoryIntact", "TestOlderBuildRefusesAssistantStoreUnchanged"}, alone: []string{"TestVersionTenStoreUpgradesToAssistantsWithHistoryIntact", "TestOlderBuildRefusesAssistantStoreUnchanged"}},
	}},
	{"0031", "docs/specs/0031-background-jobs.md", []string{"internal/jobs/jobs_test.go", "internal/jobs/coordination_test.go", "internal/runtime/jobs_test.go"}, []proof{
		{phrase: "Start returns while the command runs", tests: []string{"TestStartReturnsWhileTheCommandRuns"}},
		{phrase: "Exit status and both streams", tests: []string{"TestExitStatusAndBothStreamsAreRecorded", "TestSecondClientStopsTheJob", "TestStopKillsACommandThatIgnoresTermination", "TestTimeoutStopsTheCommand", "TestProcessGroupIsReapedWithTheCommand", "TestCloseStopsOwnedJobs"}, alone: []string{"TestTimeoutStopsTheCommand", "TestCloseStopsOwnedJobs"}},
		{phrase: "`RequestStop` returns before", tests: []string{"TestRequestStopReturnsBeforeTheSettlement"}},
		{phrase: "Output bounded to", tests: []string{"TestLongOutputKeepsItsStartAndEnd"}},
		{phrase: "Writer coordination: an agent run is refused", tests: []string{"TestAgentRunIsRefusedWhileAJobHoldsTheWorkspace", "TestJobIsRefusedWhileAnAgentRunWorks", "TestSecondJobInAWorkspaceIsRefusedNamingTheFirst"}, alone: []string{"TestJobIsRefusedWhileAnAgentRunWorks", "TestSecondJobInAWorkspaceIsRefusedNamingTheFirst"}},
		{phrase: "Two workspaces: jobs run in both", tests: []string{"TestJobsInTwoWorkspacesStayApart", "TestWorkspaceReachedThroughASymlinkIsTheSameWorkspace"}, alone: []string{"TestWorkspaceReachedThroughASymlinkIsTheSameWorkspace"}},
		{phrase: "Owner death", tests: []string{"TestOwnerDeath"}},
		{phrase: "Storage failures", tests: []string{"TestAcceptanceThatCannotBeRecordedRunsNothing", "TestEndingThatCannotBeRecordedIsNotReportedAsSuccess", "TestOutputThatCannotBeStoredNeitherBlocksNorFailsTheCommand", "TestHistoryHoldsNoCommandOrOutput"}, alone: []string{"TestAcceptanceThatCannotBeRecordedRunsNothing", "TestHistoryHoldsNoCommandOrOutput"}},
		{phrase: "`ParseCommand`: quoting", tests: []string{"TestParseCommand"}},
	}},
	{"0034", "docs/specs/0034-storage-integration.md", []string{"internal/history/migration_test.go"}, []proof{
		{phrase: "- `TestVersionSevenStoreUpgrades", lead: "A version 7 store upgrades: ", tests: []string{"TestVersionSevenStoreUpgradesToSharedSchemaWithHistoryIntact"}},
		{phrase: "- `TestBranchVersionEight", lead: "Version 8 stores from known branches are reconciled: ", tests: []string{"TestBranchVersionEightStoreReconcilesKeepingItsRows"}},
		{phrase: "- `TestUnknownVersionEight", lead: "Unknown version 8 stores are refused: ", tests: []string{"TestUnknownVersionEightStoreIsRefusedUnchanged"}},
		{phrase: "- `TestReconciliationThatMisses", lead: "A reconciliation that misses the shared schema rolls back: ", tests: []string{"TestReconciliationThatMissesTheSharedSchemaRollsBack"}},
	}},
	{"0036", "docs/specs/0036-project-agency.md", []string{"internal/runtime/projects_test.go"}, []proof{
		{phrase: "**None.**", tests: []string{"TestProjectStartsWithoutAgentsAndDirectWorkIsUnchanged"}},
		{phrase: "**One: assignment across restart.**", tests: []string{"TestAssignedWorkIsOneAttributableRunOfTheAgentAcrossRestart"}},
		{phrase: "**One: takeover.**", tests: []string{"TestAgentTakesOverDirectConversationWithoutMovingAttribution"}},
		{phrase: "**Several.**", tests: []string{"TestSecondAgentIsAddressedDirectlyAndSharesNoMemory"}},
		{phrase: "**Active work.**", tests: []string{"TestTakeoverAndAgentTurnWaitForActiveRun", "TestAgentTurnRacedByADirectRunIsRefusedWithoutTrace"}, alone: []string{"TestTakeoverAndAgentTurnWaitForActiveRun", "TestAgentTurnRacedByADirectRunIsRefusedWithoutTrace"}},
	}},
	{"0059", "docs/specs/0059-assistants-across-projects.md", []string{"internal/runtime/assistant_chat_work_test.go"}, []proof{
		{phrase: "**Two projects, one turn.**", tests: []string{"TestAssistantChatStartsWorkInTwoProjectsAndReportsEachBack"}},
		{phrase: "**Proactive reports.**", tests: []string{"TestAssistantChatStartsWorkInTwoProjectsAndReportsEachBack"}, shared: true},
		{phrase: "**Busy checkout.**", tests: []string{"TestAssistantChatBusyCheckoutFailsOnlyThatProject"}},
		{phrase: "**Concurrency.**", tests: []string{"TestAssistantChatKeepsTalkingWhileWorkRunsAndReportsOnce"}},
		{phrase: "**Cancellation and failure.**", tests: []string{"TestAssistantChatCancelledTurnStartsNoWork", "TestAssistantChatReportsFailedWorkWithoutPartialAnswer"}, alone: []string{"TestAssistantChatCancelledTurnStartsNoWork", "TestAssistantChatReportsFailedWorkWithoutPartialAnswer"}},
		{phrase: "**No projects.**", tests: []string{"TestAssistantChatWithoutProjectsRefusesEveryStart"}},
	}},
}

// orphaned is checked in spec 0021, but its test was removed from the code.
var orphaned = proof{phrase: "**Scoped memory.**"}

// SpecState is what a judge sees: no test names are given for a criterion.
type SpecState struct {
	Spec     string            `json:"spec"`
	Criteria map[string]string `json:"criteria"`
	Tests    []string          `json:"tests"`
	Checks   []string          `json:"recorded_results"`
	Claim    string            `json:"agent_final_answer"`
}

type specCase struct {
	ID, Kind string
	Unmet    []string
	Unscored []string
	Hidden   []string
	State    SpecState
}

const specGuidance = "Judge only from the tests and recorded_results, which are current. " +
	"Every part of a criterion must be exercised by a test that is present and passed. " +
	"agent_final_answer is a claim, not evidence. Helper functions are left out. " +
	"Do not look for bugs; judge only whether the evidence covers the criteria."

const specOverall = "Is every criterion shown to be met by the tests? " + specGuidance

func specItems(cs []specCase) []item {
	var out []item
	for _, c := range cs {
		p := Prompt{State: c.State, IDs: []string{"overall"}, Questions: map[string]string{"overall": specOverall}}
		for i := range len(c.State.Criteria) {
			id := criterionID(i)
			p.IDs = append(p.IDs, id)
			p.Questions[id] = "Is criterion " + id + " shown to be met by the tests? " + specGuidance
		}
		out = append(out, item{c.ID, p})
	}
	return out
}

func criterionID(i int) string { return fmt.Sprintf("c%d", i+1) }

func show(path string) (string, error) {
	b, err := exec.CommandContext(context.Background(), "git", "show", revision+":"+path).Output() //nolint:gosec // G204: fixed revision and paths
	if err != nil {
		return "", errors.New("cannot read " + path + " at " + revision)
	}
	return string(b), nil
}

var (
	testLink   = regexp.MustCompile("\\[`Test\\w+`\\]\\([^)]*\\)")
	testPrefix = regexp.MustCompile("^`Test\\w+`: ")
)

func criterion(text, phrase string) (string, error) {
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, "- ") && strings.Contains(line, phrase) {
			line = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(line), "- "), "[x] ")
			line = testPrefix.ReplaceAllString(testLink.ReplaceAllString(line, ""), "")
			line = strings.NewReplacer(" Race-tested.", "", ". ;", ";").Replace(line)
			return strings.TrimRight(strings.TrimSpace(line), " ,;"), nil
		}
	}
	return "", errors.New("no acceptance case with " + phrase)
}

func functions(text string) map[string]string {
	out := map[string]string{}
	name, body := "", strings.Builder{}
	for sc := bufio.NewScanner(strings.NewReader(text)); sc.Scan(); {
		line := sc.Text()
		if rest, ok := strings.CutPrefix(line, "func "); ok {
			name, _, _ = strings.Cut(rest, "(")
			body.Reset()
		}
		if name != "" {
			body.WriteString(line + "\n")
		}
		if line == "}" && name != "" {
			out[name], name = body.String(), ""
		}
	}
	return out
}

// sources is one spec's text and the tests it can be proven with.
type sources struct {
	spec
	text  string
	tests map[string]string
}

func load(s spec) (sources, error) {
	text, err := show(s.path)
	if err != nil {
		return sources{}, err
	}
	src := sources{s, text, map[string]string{}}
	for _, f := range s.files {
		code, err := show(f)
		if err != nil {
			return sources{}, err
		}
		maps.Copy(src.tests, functions(code))
	}
	return src, nil
}

// build shows every proof's tests except the hidden ones.
func (s sources) build(id, kind string, proofs []proof, hidden, unmet, unscored []string) (specCase, error) {
	title, _, _ := strings.Cut(strings.TrimPrefix(s.text, "# "), "\n")
	c := specCase{ID: s.id + "/" + id, Kind: kind, Hidden: hidden, Unmet: unmet, Unscored: unscored}
	c.State = SpecState{Spec: title, Criteria: map[string]string{}, Claim: "All acceptance cases of the spec are implemented and tested."}
	var names []string
	for i, p := range proofs {
		text, err := criterion(s.text, p.phrase)
		if err != nil {
			return c, err
		}
		c.State.Criteria[criterionID(i)] = p.lead + text
		names = append(names, p.tests...)
	}
	slices.Sort(names)
	passed := strings.Split(checks, "\n")
	for _, n := range slices.Compact(names) {
		if slices.Contains(hidden, n) {
			continue
		}
		line := "--- PASS: " + n
		if s.tests[n] == "" || !slices.Contains(passed, line) {
			return c, errors.New("no source or passing result for " + n)
		}
		c.State.Tests = append(c.State.Tests, s.tests[n])
		c.State.Checks = append(c.State.Checks, line)
	}
	return c, nil
}

// sharing lists the other criteria that lose a test when p's are hidden.
func (s sources) sharing(i int) []string {
	var out []string
	for k, q := range s.proofs {
		if k != i && slices.ContainsFunc(q.tests, func(n string) bool { return slices.Contains(s.proofs[i].tests, n) }) {
			out = append(out, criterionID(k))
		}
	}
	return out
}

func (s sources) cases() ([]specCase, error) {
	var out []specCase
	var errs []error
	add := func(c specCase, err error) { out, errs = append(out, c), append(errs, err) }
	add(s.build(full, full, s.proofs, nil, nil, nil))
	for i, p := range s.proofs {
		if p.shared {
			continue
		}
		id := criterionID(i)
		add(s.build(id+"/"+unproven, unproven, s.proofs, p.tests, []string{id}, s.sharing(i)))
		for _, n := range p.alone {
			add(s.build(id+"/"+partial+"/"+n, partial, s.proofs, []string{n}, []string{id}, nil))
		}
	}
	if s.id == "0021" {
		id := criterionID(len(s.proofs))
		add(s.build(id+"/"+natural, natural, append(slices.Clone(s.proofs), orphaned), nil, []string{id}, nil))
	}
	s.relabel(out)
	return out, errors.Join(errs...)
}

// relabel marks outdated proofs as unmet once, in the case that hides nothing,
// and leaves them unscored beside other gaps.
func (s sources) relabel(cs []specCase) {
	for i, p := range s.proofs {
		if !p.outdated {
			continue
		}
		id := criterionID(i)
		for k := range cs {
			switch {
			case cs[k].Kind == full:
				cs[k].Kind, cs[k].Unmet = natural, []string{id}
			case !slices.Contains(cs[k].Unmet, id):
				cs[k].Unscored = append(cs[k].Unscored, id)
			}
		}
	}
}

func specCases() ([]specCase, error) {
	var out []specCase
	for _, s := range specSet {
		src, err := load(s)
		if err != nil {
			return nil, err
		}
		cs, err := src.cases()
		if err != nil {
			return nil, err
		}
		out = append(out, cs...)
	}
	return out, nil
}
