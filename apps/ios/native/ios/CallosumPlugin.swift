import SwiftUI
import UIKit

final class CallosumPlugin: MyGoPlugin {
    private let model = Model()

    init() {
        let model = model
        PluginHost.registerView("callosum") { _, _ in
            MainActor.assumeIsolated {
                act("shown")
                return ControllerView(UIHostingController(rootView: RootView(model: model)))
            }
        }
        let center = NotificationCenter.default
        center.addObserver(forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main) { _ in act("background") }
        center.addObserver(forName: UIApplication.willEnterForegroundNotification, object: nil, queue: .main) { _ in act("foreground") }
    }

    func call(_ method: String, _ args: [String: Any], _ reply: @escaping PluginReply) {
        guard method == "state" else {
            reply(.failure(PluginFailure("NoMethod", method)))
            return
        }
        do {
            let state = try AppState(json: args)
            MainActor.assumeIsolated { model.take(state) }
            reply(.success(nil))
        } catch {
            reply(.failure(PluginFailure("BadState", "\(error)")))
        }
    }
}

func act(_ what: String, _ details: [String: String] = [:]) {
    PluginHost.emit("callosum", "action", details.merging(["do": what]) { $1 })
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
