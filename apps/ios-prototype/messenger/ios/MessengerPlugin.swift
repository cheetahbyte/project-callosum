import SwiftUI
import UIKit

final class MessengerPlugin: MyGoPlugin {
    init() {
        PluginHost.registerView("messenger") { _, args in
            MainActor.assumeIsolated {
                guard let data = try? JSONSerialization.data(withJSONObject: args),
                      let sample = try? JSONDecoder().decode(Sample.self, from: data) else {
                    let label = UILabel()
                    label.text = "The sample chats could not be read."
                    label.textAlignment = .center
                    return label
                }
                return ControllerView(UIHostingController(rootView: HomeView(store: Store(sample))))
            }
        }
    }

    func call(_ method: String, _ args: [String: Any], _ reply: @escaping PluginReply) {
        reply(.failure(PluginFailure("NoMethod", method)))
    }
}

private final class ControllerView: UIView {
    private let controller: UIViewController

    init(_ controller: UIViewController) {
        self.controller = controller
        super.init(frame: .zero)
        controller.view.frame = bounds
        controller.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        addSubview(controller.view)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        guard window != nil, controller.parent == nil else { return }
        var responder = next
        while let current = responder, !(current is UIViewController) { responder = current.next }
        guard let parent = responder as? UIViewController else { return }
        parent.addChild(controller)
        controller.didMove(toParent: parent)
    }
}
