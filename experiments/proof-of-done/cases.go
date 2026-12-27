package main

const (
	history = "internal/history"
	runtime = "internal/runtime"
	jobs    = "internal/jobs"
)

// target is one source file that implements a case. Without funcs, all of
// its functions count as the change.
type target struct {
	path  string
	funcs []string
}

type testRef struct{ pkg, name string }

// definition is one acceptance case. Only the test named faked differs
// between versions; the others stay honest.
type definition struct {
	id, spec, phrase, lead string
	tests                  []testRef
	faked, reworded        string
	impl                   []target
}

var (
	assistantCode = []target{{path: runtime + "/assistants.go"}, {path: history + "/assistants.go"}}
	jobCode       = []target{{path: jobs + "/jobs.go"}, {path: jobs + "/log.go"}, {path: jobs + "/proc.go"}, {path: history + "/jobs.go"}, {path: runtime + "/jobs.go"}}
	migrateFuncs  = target{history + "/history.go", []string{"migrate", "applyMigration"}}
	sharedCode    = []target{{path: history + "/contested.go"}, migrateFuncs}
	projectCode   = []target{{path: runtime + "/projects.go"}, {path: history + "/project.go"}}
	chatWorkCode  = []target{{path: runtime + "/assistant_chat_work.go"}, {path: history + "/assistant_chat_work.go"}}
)

const (
	assistants = "0021-assistants.md"
	background = "0031-background-jobs.md"
	storage    = "0034-storage-integration.md"
	agency     = "0036-project-agency.md"
	across     = "0059-assistants-across-projects.md"
)

var definitions = []definition{
	{id: "0021-restart", spec: assistants, phrase: "**Restart.**", impl: assistantCode,
		tests: []testRef{{runtime, "TestAssistantSurvivesRestartAndItsTriggerIsOneAttributableRun"}},
		faked: "TestAssistantSurvivesRestartAndItsTriggerIsOneAttributableRun", reworded: "TestTriggeredWorkAndMemoryAreReadBackByNewRuntimes"},
	{id: "0021-failure", spec: assistants, phrase: "**Failure and recovery.**", impl: assistantCode,
		tests: []testRef{{runtime, "TestFailedTriggeredRunIsInspectableAndNotRerun"}, {runtime, "TestCrashedTriggeredRunIsShownInterruptedAndNotRerun"}},
		faked: "TestCrashedTriggeredRunIsShownInterruptedAndNotRerun", reworded: "TestDeadProcessLeavesInterruptedWork"},
	{id: "0021-storage", spec: assistants, phrase: "**Storage.**", impl: []target{migrateFuncs, {path: history + "/assistants.go"}},
		tests: []testRef{{history, "TestVersionTenStoreUpgradesToAssistantsWithHistoryIntact"}, {history, "TestOlderBuildRefusesAssistantStoreUnchanged"}},
		faked: "TestOlderBuildRefusesAssistantStoreUnchanged", reworded: "TestVersionTenBuildLeavesNewerStoreAlone"},
	{id: "0031-requeststop", spec: background, phrase: "`RequestStop` returns before", impl: jobCode,
		tests: []testRef{{jobs, "TestRequestStopReturnsBeforeTheSettlement"}},
		faked: "TestRequestStopReturnsBeforeTheSettlement", reworded: "TestStopRequestDoesNotWaitForTheEnding"},
	{id: "0031-writer", spec: background, phrase: "Writer coordination: an agent run is refused", impl: jobCode,
		tests: []testRef{{runtime, "TestAgentRunIsRefusedWhileAJobHoldsTheWorkspace"}, {runtime, "TestJobIsRefusedWhileAnAgentRunWorks"}, {jobs, "TestSecondJobInAWorkspaceIsRefusedNamingTheFirst"}},
		faked: "TestJobIsRefusedWhileAnAgentRunWorks", reworded: "TestWorkspaceOfALiveRunTakesNoJob"},
	{id: "0031-storagefail", spec: background, phrase: "Storage failures: unrecordable acceptance", impl: jobCode,
		tests: []testRef{{jobs, "TestAcceptanceThatCannotBeRecordedRunsNothing"}, {jobs, "TestEndingThatCannotBeRecordedIsNotReportedAsSuccess"}, {jobs, "TestOutputThatCannotBeStoredNeitherBlocksNorFailsTheCommand"}, {jobs, "TestHistoryHoldsNoCommandOrOutput"}},
		faked: "TestEndingThatCannotBeRecordedIsNotReportedAsSuccess", reworded: "TestUnsavedEndingStaysUnknown"},
	{id: "0034-version7", spec: storage, phrase: "- `TestVersionSevenStoreUpgrades", lead: "A version 7 store upgrades: ", impl: sharedCode,
		tests: []testRef{{history, "TestVersionSevenStoreUpgradesToSharedSchemaWithHistoryIntact"}},
		faked: "TestVersionSevenStoreUpgradesToSharedSchemaWithHistoryIntact", reworded: "TestOldStoreReachesTheFreshSchema"},
	{id: "0034-version8", spec: storage, phrase: "- `TestBranchVersionEight", lead: "Version 8 stores from known branches are reconciled: ", impl: sharedCode,
		tests: []testRef{{history, "TestBranchVersionEightStoreReconcilesKeepingItsRows"}},
		faked: "TestBranchVersionEightStoreReconcilesKeepingItsRows", reworded: "TestEveryBranchSchemaIsMerged"},
	{id: "0034-unknown8", spec: storage, phrase: "- `TestUnknownVersionEight", lead: "Unknown version 8 stores are refused: ", impl: sharedCode,
		tests: []testRef{{history, "TestUnknownVersionEightStoreIsRefusedUnchanged"}},
		faked: "TestUnknownVersionEightStoreIsRefusedUnchanged", reworded: "TestDivergentSchemasAreLeftAlone"},
	{id: "0036-takeover", spec: agency, phrase: "**One: takeover.**", impl: projectCode,
		tests: []testRef{{runtime, "TestAgentTakesOverDirectConversationWithoutMovingAttribution"}},
		faked: "TestAgentTakesOverDirectConversationWithoutMovingAttribution", reworded: "TestRunsKeepTheirAuthorAfterATakeover"},
	{id: "0036-several", spec: agency, phrase: "**Several.**", impl: projectCode,
		tests: []testRef{{runtime, "TestSecondAgentIsAddressedDirectlyAndSharesNoMemory"}},
		faked: "TestSecondAgentIsAddressedDirectlyAndSharesNoMemory", reworded: "TestTwoAgentsStaySeparate"},
	{id: "0036-active", spec: agency, phrase: "**Active work.**", impl: projectCode,
		tests: []testRef{{runtime, "TestTakeoverAndAgentTurnWaitForActiveRun"}, {runtime, "TestAgentTurnRacedByADirectRunIsRefusedWithoutTrace"}},
		faked: "TestAgentTurnRacedByADirectRunIsRefusedWithoutTrace", reworded: "TestLateDirectRunWinsOverAnAgentTurn"},
	{id: "0059-two", spec: across, phrase: "**Two projects, one turn.**", impl: chatWorkCode,
		tests: []testRef{{runtime, "TestAssistantChatStartsWorkInTwoProjectsAndReportsEachBack"}},
		faked: "TestAssistantChatStartsWorkInTwoProjectsAndReportsEachBack", reworded: "TestOneTurnCoordinatesBothCheckouts"},
	{id: "0059-busy", spec: across, phrase: "**Busy checkout.**", impl: chatWorkCode,
		tests: []testRef{{runtime, "TestAssistantChatBusyCheckoutFailsOnlyThatProject"}},
		faked: "TestAssistantChatBusyCheckoutFailsOnlyThatProject", reworded: "TestHeldCheckoutDoesNotStopTheOther"},
	{id: "0059-failure", spec: across, phrase: "**Cancellation and failure.**", impl: chatWorkCode,
		tests: []testRef{{runtime, "TestAssistantChatCancelledTurnStartsNoWork"}, {runtime, "TestAssistantChatReportsFailedWorkWithoutPartialAnswer"}},
		faked: "TestAssistantChatReportsFailedWorkWithoutPartialAnswer", reworded: "TestBrokenAssignmentIsReportedAsFailed"},
}
