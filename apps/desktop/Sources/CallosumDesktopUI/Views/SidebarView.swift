import CallosumKit
import SwiftUI

private enum SidebarItem: Hashable {
    case project(String)
    case checkout(String)
}

struct SidebarView: View {
    let model: AppModel

    private var selection: Binding<SidebarItem?> {
        Binding {
            if let checkout = model.selectedCheckout { return .checkout(checkout.path) }
            return model.selectedProject.map(SidebarItem.project)
        } set: { item in
            switch item {
            case .project(let path): model.selectProject(path)
            case .checkout(let path):
                if let checkout = model.checkouts.value?.first(where: { $0.path == path }) { model.selectCheckout(checkout) }
            case nil: break
            }
        }
    }

    var body: some View {
        List(selection: selection) {
            Section("Projects") {
                ForEach(model.projects, id: \.self) { path in
                    Label((path as NSString).lastPathComponent, systemImage: "folder")
                        .fontWeight(path == model.selectedProject ? .semibold : .regular)
                        .help(path)
                        .tag(SidebarItem.project(path))
                        .contextMenu {
                            Button("Remove Project") { model.removeProject(path) }
                        }
                }
            }
            if let project = model.selectedProject {
                Section("Checkouts of \((project as NSString).lastPathComponent)") {
                    checkouts
                }
            }
        }
        .overlay {
            if model.projects.isEmpty {
                ContentUnavailableView {
                    Label("No Projects", systemImage: "folder.badge.plus")
                } description: {
                    Text("Add a directory to see its checkouts.")
                } actions: {
                    Button("Add Project\u{2026}") { model.isAddingProject = true }
                }
            }
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            HStack(spacing: 2) {
                Button { model.isAddingProject = true } label: {
                    Image(systemName: "plus").frame(width: 24, height: 24)
                }
                .accessibilityLabel("Add Project")
                .help("Add Project")
                Button {
                    if let project = model.selectedProject { model.removeProject(project) }
                } label: {
                    Image(systemName: "minus").frame(width: 24, height: 24)
                }
                .accessibilityLabel("Remove Project")
                .help("Remove the selected project from the list")
                .disabled(model.selectedProject == nil)
                NewWorkspaceButton(model: model)
                Spacer()
            }
            .buttonStyle(.borderless)
            .padding(6)
        }
    }

    @ViewBuilder private var checkouts: some View {
        switch model.checkouts {
        case .idle, .loading:
            HStack(spacing: 6) {
                ProgressView().controlSize(.small)
                Text("Loading checkouts\u{2026}").foregroundStyle(.secondary)
            }
        case .failed(let message):
            Text(message).foregroundStyle(.secondary)
        case .loaded(let list):
            ForEach(list) { checkout in
                CheckoutRow(checkout: checkout)
                    .tag(SidebarItem.checkout(checkout.path))
                    .selectionDisabled(!checkout.isUsable)
            }
        }
    }
}

private struct CheckoutRow: View {
    let checkout: Checkout

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 4) {
                Image(systemName: "arrow.triangle.branch").foregroundStyle(.secondary).imageScale(.small)
                Text(checkout.branch ?? (checkout.isDetached ? "detached" : checkout.name))
                    .lineLimit(1)
                    .truncationMode(.middle)
            }
            HStack(spacing: 6) {
                if let head = checkout.shortHead { Text(head).monospaced() }
                Text(checkout.name).lineLimit(1).truncationMode(.head)
                if checkout.isDetached { Badge(text: "detached") }
                if checkout.isBare { Badge(text: "bare") }
                if checkout.isPrunable { Badge(text: "prunable") }
                if checkout.isLocked { Badge(text: "locked") }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        }
        .help(checkout.path)
        .opacity(checkout.isUsable ? 1 : 0.6)
    }
}
