import CallosumKit
import SwiftUI

/// Explicitly creates a clean checkout from the current checkout's commit.
struct NewWorkspaceButton: View {
    let model: AppModel

    var body: some View {
        Button {
            model.createWorkspace()
        } label: {
            Label(model.workspaceCreation == .loading ? "Creating Checkout…" : "New Checkout",
                  systemImage: "plus.square.on.square")
        }
        .disabled(!model.canCreateWorkspace)
    }
}
