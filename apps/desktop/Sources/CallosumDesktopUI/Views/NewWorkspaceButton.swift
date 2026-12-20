import CallosumKit
import SwiftUI

/// Creates a second, clean checkout of the selected one for a parallel
/// assignment, then the model selects it with a new conversation. Shows
/// progress while the command works and explains a refusal. Self-contained:
/// place it in any toolbar, bar or menu that has the model.
struct NewWorkspaceButton: View {
    let model: AppModel

    private var failure: String? {
        if case .failed(let message) = model.workspaceCreation { message } else { nil }
    }

    var body: some View {
        Button {
            model.createWorkspace()
        } label: {
            if model.workspaceCreation == .loading {
                ProgressView().controlSize(.small).frame(width: 24, height: 24)
            } else {
                Image(systemName: "plus.square.on.square").frame(width: 24, height: 24)
            }
        }
        .accessibilityLabel("New Checkout")
        .help(model.workspaceCreation == .loading
            ? "Creating a checkout\u{2026}"
            : "New Checkout: a clean checkout of the selected one's commit for a second assignment in parallel. The selected checkout is not changed.")
        .disabled(!model.canCreateWorkspace)
        .alert("Cannot Create a Checkout", isPresented: Binding {
            failure != nil
        } set: { shown in
            if !shown { model.dismissWorkspaceCreation() }
        }) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(failure ?? "")
        }
    }
}
