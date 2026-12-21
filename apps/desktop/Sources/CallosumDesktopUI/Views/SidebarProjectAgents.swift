import CallosumKit
import SwiftUI

/// The view is mounted only while expanded. A new request clears the old
/// project's results, and cancellation prevents late results from applying.
struct SidebarProjectAgents: View {
    let directory: String?
    let executable: URL?
    @State private var agents: Loadable<[ProjectAgent]> = .idle

    private struct Request: Equatable {
        let directory: String
        let executable: URL
    }

    private var request: Request? {
        guard let directory, let executable else { return nil }
        return Request(directory: directory, executable: executable)
    }

    var body: some View {
        Group {
            if directory == nil {
                note("Select a project to see its agents.")
            } else if executable == nil {
                note("Project agents unavailable.").help("Choose Callosum in Settings.")
            } else {
                switch agents {
                case .idle, .loading:
                    note("Loading agents…")
                case .failed(let reason):
                    note("Couldn’t load project agents.").help(reason)
                case .loaded(let members) where members.isEmpty:
                    note("No project agents yet.")
                case .loaded(let members):
                    ForEach(members) { agent in
                        Label(agent.name, systemImage: "person.crop.circle")
                            .font(.subheadline)
                            .lineLimit(1)
                            .help(agent.name)
                            .padding(.horizontal, 9)
                            .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading)
                    }
                }
            }
        }
        .task(id: request) {
            guard let request else { return }
            agents = .loading
            do {
                let tool = Callosum(executable: request.executable,
                                    checkout: URL(fileURLWithPath: request.directory, isDirectory: true))
                let members = try await tool.projectAgents()
                guard !Task.isCancelled else { return }
                agents = .loaded(members)
            } catch {
                guard !Task.isCancelled else { return }
                agents = .failed(error.localizedDescription)
            }
        }
    }

    private func note(_ text: String) -> some View {
        Text(text).font(.caption).foregroundStyle(.secondary).padding(.horizontal, 9).padding(.vertical, 4)
    }
}
