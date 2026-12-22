import AppKit
import CallosumKit
import SwiftUI

/// Selects the active checkout for the current project, and holds its less frequent actions.
struct CheckoutMenu: View {
    let model: AppModel
    let showHostStatus: () -> Void

    var body: some View {
        LazyMenuButton {
            menuItems
        } label: {
            if model.workspaceCreation == .loading {
                Label("Creating Checkout…", systemImage: "hourglass")
            } else {
                HStack(spacing: 5) {
                    Image(systemName: "arrow.triangle.branch")
                    Text(model.selectedCheckout.map { title(of: $0) } ?? "Checkouts")
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .frame(maxWidth: 140)
                        .fixedSize()
                    Image(systemName: "chevron.down")
                        .font(.system(size: 9, weight: .semibold))
                        .foregroundStyle(.secondary)
                }
                .padding(.horizontal, 4)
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

    private var menuItems: [NSMenuItem] {
        let checkouts = usableCheckouts
        let selected = model.selectedCheckout?.path
        var items: [NSMenuItem] = checkouts.map { checkout in
            ActionMenuItem(menuTitle(of: checkout), selected: checkout.path == selected) {
                if checkout.path != model.selectedCheckout?.path { model.selectCheckout(checkout) }
            }
        }
        if !items.isEmpty {
            if !checkouts.contains(where: { $0.path == selected }) {
                items.insert(ActionMenuItem("No Checkout Selected", selected: true, enabled: false) {}, at: 0)
            }
            items.append(.separator())
        }
        let creating = model.workspaceCreation == .loading
        items.append(ActionMenuItem(creating ? "Creating Checkout…" : "New Checkout", image: "plus.square.on.square",
                                    enabled: model.canCreateWorkspace) { model.createWorkspace() })
        items.append(.separator())
        items.append(ActionMenuItem("Refresh Project", image: "arrow.clockwise") { model.refresh() })
        items.append(ActionMenuItem("Host Status…", image: "server.rack",
                                    enabled: model.selectedCheckout != nil, handler: showHostStatus))
        return items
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
