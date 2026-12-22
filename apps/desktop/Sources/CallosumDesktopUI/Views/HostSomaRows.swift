import AppKit
import CallosumKit
import SwiftUI

/// The rows that connect one runtime to its user's Soma account.
struct HostSomaRows: View {
    @Bindable var soma: HostSoma
    /// The runtime's name, such as a host's address.
    let place: String
    @Environment(\.openURL) private var openURL
    @State private var isDisconnecting = false

    var body: some View {
        if let signIn = soma.openSignIn {
            approval(signIn)
        } else {
            connection
        }
        if let failure = soma.failure {
            Label(failure, systemImage: "exclamationmark.triangle").textSelection(.enabled)
        }
    }

    @ViewBuilder private func approval(_ signIn: SomaStatus.SignIn) -> some View {
        LabeledContent {
            if let code = signIn.userCode {
                Text(verbatim: code)
                    .font(.title2.monospaced())
                    .textSelection(.enabled)
                    .accessibilityLabel("Verification code \(code.map(String.init).joined(separator: " "))")
                Button("Copy Code", systemImage: "doc.on.doc") {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(code, forType: .string)
                }
                .labelStyle(.iconOnly)
                .buttonStyle(.borderless)
                .help("Copy Code")
            } else {
                ProgressView().controlSize(.small)
            }
        } label: {
            Text("Soma code")
            Text(signIn.needsCodeTyped
                 ? "Sign in to \(signIn.endpoint) and enter this code to connect \(place)."
                 : "Sign in to \(signIn.endpoint), check that it shows this code, then approve \(place).")
        }
        if let expires = signIn.expiresAt, expires > .now {
            LabeledContent("Expires in") { Text(timerInterval: .now...expires).monospacedDigit() }
        }
        HStack {
            if let page = signIn.approvalPage {
                Button("Open Approval Page") { openURL(page) }
                    .buttonStyle(.borderedProminent)
                    .help(page.absoluteString)
            }
            Button("Cancel") { Task { await soma.cancel() } }
            Spacer()
            ProgressView("Waiting for approval…").controlSize(.small)
        }
        .disabled(soma.isChanging)
    }

    @ViewBuilder private var connection: some View {
        LabeledContent {
            if soma.isChanging { ProgressView().controlSize(.small) }
        } label: {
            Text("Soma")
            Text(soma.summary).textSelection(.enabled)
            if let outcome = soma.outcome { Text(outcome).textSelection(.enabled) }
            if let notice = soma.notice { Text(notice).textSelection(.enabled) }
            if soma.isThisMac, soma.status?.state == .missing {
                Text("Only needed to run assistants and agents on this Mac. Paired hosts use their own connections.")
            }
            if soma.status?.hasFullAccess == true {
                Text("This connection has full account access. Reconnect to limit it to inference, then revoke the old one in Soma.")
            }
        }
        TextField("Soma server", text: $soma.endpoint, prompt: Text(verbatim: "https://soma.example"))
            .autocorrectionDisabled()
            .onSubmit(connect)
            .disabled(soma.isChanging)
            .help("Chats stay tied to the server they started with. Another server needs new chats.")
        HStack {
            Button(soma.isConnected ? "Reconnect Soma" : "Connect Soma", action: connect)
            if soma.isConnected {
                Button("Disconnect…") { isDisconnecting = true }
                    .accessibilityLabel("Disconnect \(place) from Soma")
                if let page = soma.status?.accountPage {
                    Button("Manage in Soma") { openURL(page) }
                        .help("Set your account’s default model and review connected applications.")
                }
            }
        }
        .disabled(soma.isChanging)
        .alert("Disconnect \(place) from Soma?", isPresented: $isDisconnecting) {
            Button("Disconnect", role: .destructive) { Task { await soma.disconnect() } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("Work that needs a model stops here. Other computers stay connected, and chats are kept.")
        }
        if soma.canChooseModel {
            LabeledContent {
                SomaModelPicker(soma: soma, source: place)
            } label: {
                Text("Model")
                Text(verbatim: soma.modelName)
            }
        }
    }

    private func connect() { Task { await soma.connect() } }
}

/// Chooses the default model of one runtime, or follows the Soma account.
struct SomaModelPicker: View {
    let soma: HostSoma
    let source: String

    var body: some View {
        TurnModelPicker(choice: Binding { soma.status?.ownChoice ?? .init() } set: { choice in
            Task { await soma.choose(choice) }
        }, isNew: true, discover: { try await soma.models() }, hostDefault: true,
                        accountDefault: soma.status?.knowsAccountDefault == true, source: source)
    }
}
