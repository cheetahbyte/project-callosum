import CallosumKit
import SwiftUI

/// A secondary toolbar control; the checkout list is not part of navigation.
struct CheckoutMenu: View {
    let model: AppModel

    var body: some View {
        Menu {
            Menu("Switch Checkout") {
                ForEach(usableCheckouts) { checkout in
                    Button {
                        if checkout.path != model.selectedCheckout?.path {
                            model.selectCheckout(checkout)
                        }
                    } label: {
                        if checkout.path == model.selectedCheckout?.path {
                            Label(title(of: checkout), systemImage: "checkmark")
                        } else {
                            Text(title(of: checkout))
                        }
                    }
                }
            }
            .disabled(usableCheckouts.isEmpty)
            Divider()
            NewWorkspaceButton(model: model)
        } label: {
            if model.workspaceCreation == .loading {
                Label("Creating Checkout…", systemImage: "hourglass")
            } else {
                Label("Checkouts", systemImage: "arrow.triangle.branch")
            }
        }
        .labelStyle(.iconOnly)
        .accessibilityLabel("Checkouts")
        .accessibilityValue(checkoutHelp)
        .help(checkoutHelp)
        .disabled(model.selectedProject == nil)
        .alert("Cannot Create a Checkout", isPresented: Binding {
            creationFailure != nil
        } set: { shown in
            if !shown { model.dismissWorkspaceCreation() }
        }) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(creationFailure ?? "")
        }
    }

    private var usableCheckouts: [Checkout] {
        model.checkouts.value?.filter(\.isUsable) ?? []
    }

    private func title(of checkout: Checkout) -> String {
        if let branch = checkout.branch { return branch }
        return checkout.isDetached ? "\(checkout.name) (detached)" : checkout.name
    }

    private var checkoutHelp: String {
        if model.workspaceCreation == .loading { return "Creating Checkout…" }
        return model.selectedCheckout.map { "Current checkout: \(title(of: $0))" } ?? "Checkouts"
    }

    private var creationFailure: String? {
        if case .failed(let message) = model.workspaceCreation { message } else { nil }
    }
}
