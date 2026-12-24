import AppKit
import SwiftUI
import UserNotifications

/// Posts a macOS notification when work ends out of sight, and opens its chat on click.
@MainActor
public final class WorkNotifier: NSObject, UNUserNotificationCenterDelegate {
    static let enabledKey = "notifiesWhenWorkFinishes"
    private nonisolated static let destinationKey = "destination"
    static var isEnabled: Bool { UserDefaults.standard.object(forKey: enabledKey) as? Bool ?? true }

    private let model: AppModel
    private let center: UNUserNotificationCenter
    /// The permission request in progress. A second one fails while macOS still waits for the user's answer.
    private var permission: Task<Bool, Never>?

    /// Nil outside an app bundle, such as under `swift run`, where macOS has no notification center.
    public init?(_ model: AppModel) {
        guard Bundle.main.bundleURL.pathExtension == "app", Bundle.main.bundleIdentifier != nil else { return nil }
        self.model = model
        center = .current()
        super.init()
        center.delegate = self
        model.onWorkFinished = { [weak self] in self?.post($0) }
    }

    private func post(_ notice: WorkNotice) {
        guard Self.isEnabled, let destination = try? JSONEncoder().encode(notice.destination) else { return }
        let title = notice.title, body = notice.body
        Task {
            guard await isPermitted() else { return }
            let content = UNMutableNotificationContent()
            content.title = title
            content.body = body
            content.sound = .default
            content.userInfo = [Self.destinationKey: destination]
            try? await center.add(UNNotificationRequest(identifier: UUID().uuidString, content: content, trigger: nil))
        }
    }

    /// macOS asks the user only the first time.
    private func isPermitted() async -> Bool {
        if let permission { return await permission.value }
        let request = Task { (try? await center.requestAuthorization(options: [.alert, .sound])) == true }
        permission = request
        defer { permission = nil }
        return await request.value
    }

    private func open(_ destination: WorkNotice.Destination) {
        NSApp.setActivationPolicy(.regular)
        NSApp.activate()
        model.openMainWindow?()
        model.open(destination)
    }

    // The app may be in front with another chat open.
    public nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                                   withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler([.banner, .list, .sound])
    }

    public nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                                   withCompletionHandler completionHandler: @escaping () -> Void) {
        let data = response.notification.request.content.userInfo[Self.destinationKey] as? Data
        if response.actionIdentifier == UNNotificationDefaultActionIdentifier, let data,
           let destination = try? JSONDecoder().decode(WorkNotice.Destination.self, from: data) {
            Task { @MainActor in self.open(destination) }
        }
        completionHandler()
    }
}

/// Tells the model whether the main window is active, so work the user is watching sends no notification.
struct TracksActiveWindow: ViewModifier {
    let model: AppModel
    @Environment(\.appearsActive) private var active

    func body(content: Content) -> some View {
        content
            .onChange(of: active, initial: true) { model.isWindowActive = active }
            .onDisappear { model.isWindowActive = false }
    }
}

/// Its own view, so a streaming reply re-renders this and not the sidebar.
struct AssistantWorkingIndicator: View {
    let model: AppModel
    let id: String
    let host: String?

    var body: some View {
        if model.isAssistantWorking(id, host: host) { WorkingIndicator() }
    }
}

/// Marks a sidebar row whose chat is working.
struct WorkingIndicator: View {
    var body: some View {
        ProgressView()
            .controlSize(.mini)
            .frame(width: 16)
            .accessibilityLabel("Working")
            .help("Working")
    }
}
