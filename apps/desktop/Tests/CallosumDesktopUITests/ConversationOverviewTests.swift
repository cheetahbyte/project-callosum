import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

@Test func changeSummaryCountsHunkLinesButNotFileHeaders() {
    let diff = """
    diff --git a/a.sql b/a.sql
    --- a/a.sql
    +++ b/a.sql
    @@ -1,3 +1,3 @@
     keep
    --- an SQL comment
    +++ counter
    +new
    diff --git a/a.sql b/a.sql
    --- a/a.sql
    +++ b/a.sql
    @@ -9 +9 @@
    -old
    """
    let summary = ChangeSummary([
        ReviewFile(path: "a.sql", status: "MM", diff: diff, truncated: false),
        ReviewFile(path: "new.txt", status: "??", diff: "", truncated: false),
    ])
    #expect(summary.added == 2)
    #expect(summary.removed == 2)
    #expect(summary.untracked == 1)
    #expect(!summary.truncated)
}

@Test func aCutDiffMakesTheCountsLowerBounds() {
    #expect(ChangeSummary([ReviewFile(path: "a", status: ".M", diff: "", truncated: true)]).truncated)
}

@Test func aSubagentIsLabelledByItsNameOrElseItsBrief() throws {
    let agents = try JSONDecoder().decode([SavedSubagent].self, from: Data(#"""
    [{"run_id":"a","parent_run_id":"r","name":"quiet-otter","brief":"Check docs","depth":1,"status":"completed"},
     {"run_id":"b","parent_run_id":"r","brief":"\n  Check docs \nin detail","depth":1,"status":"completed"},
     {"run_id":"c","parent_run_id":"r","brief":"","depth":1,"status":"completed"}]
    """#.utf8))
    #expect(agents.map(\.label) == ["Quiet Otter", "Check docs", "Subagent"])
}
