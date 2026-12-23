import CallosumKit
import SwiftUI

/// First-message options sit in a native popover, separate from the prompt itself.
struct ConversationStartPicker: View {
    @Binding var options: ConversationStartOptions
    @State private var showing = false

    private enum Machine: String, CaseIterable {
        case automatic, local, development, testing, explicit

        var label: String {
            switch self {
            case .automatic: "Default"
            case .local: "Local"
            case .development: "Development role"
            case .testing: "Testing role"
            case .explicit: "Specific computer and workspace"
            }
        }
    }

    private var machine: Binding<Machine> {
        Binding {
            if options.requiresExplicitMachine { return .explicit }
            return options.machine.isEmpty ? .automatic : Machine(rawValue: options.machine) ?? .explicit
        } set: { choice in
            options.requiresExplicitMachine = choice == .explicit
            options.machine = choice == .automatic || choice == .explicit ? "" : choice.rawValue
        }
    }

    var body: some View {
        Button {
            showing.toggle()
        } label: {
            Label(options.isDefault ? "Chat Options" : "Chat Options •", systemImage: "slider.horizontal.3")
                .font(.caption)
        }
        .buttonStyle(.borderless)
        .help("Name the chat or choose its worktree and machine")
        .popover(isPresented: $showing, arrowEdge: .top) {
            Form {
                TextField("Name", text: $options.name, prompt: Text("Optional"))
                Toggle("Create worktree", isOn: $options.worktree)
                if options.worktree {
                    TextField("Branch", text: $options.branch, prompt: Text("New branch (optional)"))
                    TextField("Revision", text: $options.revision, prompt: Text("HEAD"))
                }
                Picker("Machine", selection: machine) {
                    ForEach(Machine.allCases, id: \.self) { value in Text(value.label).tag(value) }
                }
                if machine.wrappedValue == .explicit {
                    TextField("Computer / workspace", text: $options.machine, prompt: Text("COMPUTER/WORKSPACE"))
                }
            }
            .padding(16)
            .frame(width: 350)
        }
    }
}
