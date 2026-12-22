import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

@Test func onlyCompletedSubagentsCountAsDone() throws {
    let data = Data(#"""
    [
      {"run_id":"a","parent_run_id":"root","brief":"Review tests","depth":1,"status":"running"},
      {"run_id":"b","parent_run_id":"a","brief":"Check CLI","depth":2,"status":"completed"},
      {"run_id":"c","parent_run_id":"root","brief":"Check errors","depth":1,"status":"failed"},
      {"run_id":"d","parent_run_id":"root","brief":"Check docs","depth":1,"status":"cancelled"},
      {"run_id":"e","parent_run_id":"root","brief":"Check state","depth":1,"status":"interrupted"},
      {"run_id":"f","parent_run_id":"root","brief":"Check progress","depth":1,"status":"stopped"},
      {"run_id":"g","parent_run_id":"root","brief":"Check history","depth":1,"status":"new-status"}
    ]
    """#.utf8)
    let roster = SubagentsRoster(try JSONDecoder().decode([SavedSubagent].self, from: data))

    #expect(roster.running == 1)
    #expect(roster.done == 1)
    #expect(roster.other == 5)
    #expect(roster.agents.map(\.runID) == ["a", "b", "c", "d", "e", "f", "g"])
    #expect(roster.agents[1].parentRunID == "a")
    #expect(roster.agents[1].depth == 2)
    #expect(roster.agents.last?.status == .unknown)
}

@Test func onlyLiveWorkKeepsTheRosterRefreshing() throws {
    let data = Data(#"""
    [
      {"run_id":"a","parent_run_id":"root","brief":"Live delegate","depth":1,"status":"running"},
      {"run_id":"b","parent_run_id":"root","brief":"Failed delegate","depth":1,"status":"failed"}
    ]
    """#.utf8)
    let agents = try JSONDecoder().decode([SavedSubagent].self, from: data)
    let empty = SubagentsRead.loaded(SubagentsRoster([]))
    let live = SubagentsRead.loaded(SubagentsRoster(agents))
    let settled = SubagentsRead.loaded(SubagentsRoster(Array(agents.suffix(1))))

    #expect(!empty.shouldPoll(activeTurn: false))
    #expect(empty.shouldPoll(activeTurn: true))
    #expect(live.shouldPoll(activeTurn: false))
    #expect(!settled.shouldPoll(activeTurn: false))
    #expect(!SubagentsRead.unsupported.shouldPoll(activeTurn: true))
}
