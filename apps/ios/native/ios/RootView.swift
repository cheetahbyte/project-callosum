import SwiftUI

struct RootView: View {
    let model: Model

    var body: some View {
        switch model.state.phase {
        case .unpaired: PairView(model: model)
        case .connecting where model.state.chats.isEmpty && model.state.host.isEmpty: ProgressView("Connecting")
        default: HomeView(model: model)
        }
    }
}

private struct PairView: View {
    let model: Model

    var body: some View {
        VStack(spacing: 14) {
            Spacer()
            Mascot(look: Look(bubble: "#D65200", ink: "#FFFFFF", mascot: ##"{"shape":"chat","material":"matte","color":"#FF8A3D"}"##), size: 168)
            Text("Connect to your computer").font(.title.bold()).multilineTextAlignment(.center)
            Text("On the computer that runs Callosum, create an invitation and copy it. It works once and for ten minutes.")
                .foregroundStyle(.secondary).multilineTextAlignment(.center)
            Text("callosum device invite iphone")
                .font(.callout.monospaced()).textSelection(.enabled)
                .padding(.horizontal, 14).padding(.vertical, 10).background(Color.reply, in: .rect(cornerRadius: 12))
            if !model.state.problem.isEmpty {
                Label(model.state.problem, systemImage: "exclamationmark.circle.fill").font(.subheadline).foregroundStyle(.red).padding(.top, 6)
            }
            Spacer()
            PasteButton(payloadType: String.self) { texts in
                guard let text = texts.first else { return }
                act("pair", ["text": text])
            }
            .buttonBorderShape(.capsule).controlSize(.extraLarge).tint(.primary)
            Text("Copying on your Mac works too when both use the same Apple Account.").font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
        }
        .padding(.horizontal, 28).padding(.bottom, 20)
    }
}

struct PressStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.scaleEffect(configuration.isPressed ? 0.96 : 1).animation(.snappy(duration: 0.2), value: configuration.isPressed)
    }
}
