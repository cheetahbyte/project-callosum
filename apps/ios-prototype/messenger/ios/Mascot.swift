import SwiftUI

struct Mascot: View {
    let assistant: String
    var state = Chat.State.idle
    var animated = true
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let working = state == .working
        let frames = MascotFrames.load("\(assistant)-\(working ? "working" : "idle")")
        TimelineView(.animation(minimumInterval: 1 / 14, paused: !animated || reduceMotion)) { time in
            if !frames.isEmpty {
                let length = working ? frames.count : 2 * frames.count - 2
                let step = animated && !reduceMotion ? Int(time.date.timeIntervalSinceReferenceDate * 14) % length : 0
                Image(decorative: frames[min(step, 2 * frames.count - 2 - step)], scale: 1)
                    .resizable().interpolation(.high).scaledToFit()
            }
        }
        .accessibilityHidden(true)
    }
}

@MainActor private enum MascotFrames {
    static var cache: [String: [CGImage]] = [:]

    static func load(_ name: String) -> [CGImage] {
        if let frames = cache[name] { return frames }
        let url = Bundle.main.bundleURL.appending(path: "mascots/\(name).webp")
        let sheet = UIImage(contentsOfFile: url.path)?.preparingForDisplay()?.cgImage
        let frames = (0..<40).compactMap { i in
            sheet?.cropping(to: CGRect(x: i % 8 * 256, y: i / 8 * 256, width: 256, height: 256))
        }
        cache[name] = frames
        return frames
    }
}
