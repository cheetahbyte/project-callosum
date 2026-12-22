import AppKit
import CallosumKit
import SwiftUI

/// The rows of a personal host that connect it to its user's Soma account.
struct HostSomaRows: View {
    @Bindable var soma: HostSoma
    let address: String
    @Environment(\.openURL) private var openURL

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
            Text("Sign in to \(signIn.endpoint) and enter this code to connect \(address).")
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
        }
        TextField("Soma server", text: $soma.endpoint, prompt: Text(verbatim: "https://soma.example"))
            .autocorrectionDisabled()
            .onSubmit(connect)
            .disabled(soma.isChanging)
            .help("Chats stay tied to the server they started with. Another server needs new chats.")
        Button(soma.status?.source == .connection ? "Reconnect Soma" : "Connect Soma", action: connect)
            .disabled(soma.isChanging)
        if soma.canChooseModel {
            LabeledContent {
                TurnModelPicker(choice: model, isNew: true, discover: { try await soma.models() }, hostDefault: true, source: address)
            } label: {
                Text("Model")
                Text(verbatim: modelName)
            }
        }
    }

    private var model: Binding<TurnModelChoice> {
        Binding {
            TurnModelChoice(upstream: soma.status?.upstream ?? "", model: soma.status?.model ?? "")
        } set: { choice in
            Task { await soma.choose(choice) }
        }
    }

    private var modelName: String {
        let names = [soma.status?.upstream, soma.status?.model].compactMap { $0 }.filter { !$0.isEmpty }
        return names.isEmpty ? "Choose a model before chatting." : names.joined(separator: "/")
    }

    private func connect() { Task { await soma.connect() } }
}
