import CallosumKit
import SwiftUI

/// Selects the active checkout for the current project.
struct CheckoutMenu: View {
    let model: AppModel

    var body: some View {
        Menu {
            if !usableCheckouts.isEmpty {
                Picker("Switch Checkout", selection: checkoutSelection) {
                    if !usableCheckouts.contains(where: { $0.path == model.selectedCheckout?.path }) {
                        Text("No Checkout Selected").tag(nil as String?).disabled(true)
                    }
                    ForEach(usableCheckouts) { checkout in
                        Text(menuTitle(of: checkout)).tag(Optional(checkout.path))
                    }
                }
                .pickerStyle(.inline)
                Divider()
            }
            NewWorkspaceButton(model: model)
        } label: {
            if model.workspaceCreation == .loading {
                Label("Creating Checkout…", systemImage: "hourglass")
            } else {
                Label {
                    Text(model.selectedCheckout.map { title(of: $0) } ?? "Checkouts")
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .frame(maxWidth: 120)
                } icon: {
                    Image(systemName: "arrow.triangle.branch")
                }
            }
        }
        .accessibilityLabel("Switch Checkout")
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

    private var checkoutSelection: Binding<String?> {
        Binding {
            usableCheckouts.first { $0.path == model.selectedCheckout?.path }?.path
        } set: { path in
            guard path != model.selectedCheckout?.path,
                  let checkout = usableCheckouts.first(where: { $0.path == path }) else { return }
            model.selectCheckout(checkout)
        }
    }

    private func menuTitle(of checkout: Checkout) -> String {
        let title = title(of: checkout)
        if usableCheckouts.contains(where: { $0.path != checkout.path && self.title(of: $0) == title }) {
            return "\(title) — \(checkout.path)"
        }
        return title
    }

    private func title(of checkout: Checkout) -> String {
        if let branch = checkout.branch { return branch }
        return checkout.isDetached ? "\(checkout.name) (detached)" : checkout.name
    }

    private var checkoutHelp: String {
        if model.workspaceCreation == .loading { return "Creating Checkout…" }
        return model.selectedCheckout.map { "Current checkout: \(menuTitle(of: $0))" } ?? "No checkout selected"
    }

    private var creationFailure: String? {
        if case .failed(let message) = model.workspaceCreation { message } else { nil }
    }
}
