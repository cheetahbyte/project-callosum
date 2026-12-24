import SwiftUI

struct Mascot: View {
    let look: Look?
    var state = ChatState.idle
    var animated = true
    let size: CGFloat
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.displayScale) private var scale
    @State private var image: CGImage?
    @State private var session = MascotSession()

    var body: some View {
        ZStack {
            if let image {
                Image(decorative: image, scale: scale).resizable().scaledToFit()
            } else if let look, !MascotLibrary.available {
                Circle().fill(Color(hex: look.bubble)).padding(size * 0.14)
            }
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
        .task(id: Drawing(options: look?.mascot, state: state, still: !animated || reduceMotion)) { await draw() }
    }

    private struct Drawing: Equatable {
        let options: String?
        let state: ChatState
        let still: Bool
    }

    private func draw() async {
        guard let options = look?.mascot, MascotLibrary.available else { return }
        let working = state == .working
        let still = !animated || reduceMotion
        let pixels = min(Int(size * scale), 384)
        while !Task.isCancelled {
            let next = ContinuousClock.now + .milliseconds(working ? 42 : 66)
            guard let frame = await session.render(options, size: pixels, working: working, still: still), !Task.isCancelled else { return }
            image = frame
            if still { return }
            try? await Task.sleep(until: next, clock: .continuous)
        }
    }
}

private enum MascotLibrary {
    typealias New = @convention(c) (UnsafePointer<UInt8>?, Int, UnsafeMutablePointer<UInt8>?) -> UInt
    typealias Render = @convention(c) (UInt, UnsafePointer<UInt8>?, Int, UnsafeMutablePointer<UInt8>?, Int, UnsafeMutablePointer<UInt8>?) -> UInt
    typealias Close = @convention(c) (UInt) -> Void

    static let functions: (new: New, render: Render, close: Close)? = {
        let path = Bundle.main.bundleURL.appending(path: "Frameworks/BotMascot.framework/BotMascot").path
        guard let library = dlopen(path, RTLD_NOW), let new = dlsym(library, "mascot_v1_new"),
              let render = dlsym(library, "mascot_v1_render"), let close = dlsym(library, "mascot_v1_close") else {
            NSLog("mascots are not available: %@", dlerror().map { String(cString: $0) } ?? path)
            return nil
        }
        return (unsafeBitCast(new, to: New.self), unsafeBitCast(render, to: Render.self), unsafeBitCast(close, to: Close.self))
    }()

    static var available: Bool { functions != nil }
}

private actor MascotSession {
    private static let queue = DispatchSerialQueue(label: "mascots", qos: .userInitiated)
    nonisolated var unownedExecutor: UnownedSerialExecutor { Self.queue.asUnownedSerialExecutor() }

    private var handle: UInt = 0
    private var made = ""
    private let start = ContinuousClock.now
    private var working = false
    private var changed = ContinuousClock.now

    deinit { if handle != 0 { MascotLibrary.functions?.close(handle) } }

    func render(_ options: String, size: Int, working: Bool, still: Bool) -> CGImage? {
        guard let library = MascotLibrary.functions, size > 0 else { return nil }
        var error = [UInt8](repeating: 0, count: 512)
        let key = "\(options)\(size)"
        if made != key {
            guard var fields = (try? JSONSerialization.jsonObject(with: Data(options.utf8))) as? [String: Any] else { return nil }
            fields["size"] = size
            guard let json = try? JSONSerialization.data(withJSONObject: fields) else { return nil }
            if handle != 0 { library.close(handle) }
            handle = json.withUnsafeBytes { library.new($0.bindMemory(to: UInt8.self).baseAddress, json.count, &error) }
            made = key
            if handle == 0 { NSLog("mascot: %@", String(decoding: error.prefix { $0 != 0 }, as: UTF8.self)) }
        }
        guard handle != 0 else { return nil }
        let now = ContinuousClock.now
        if self.working != working { (self.working, changed) = (working, now) }
        let frame: [String: Any] = [
            "state": working ? "working" : "idle", "mood": "neutral", "time": seconds(start.duration(to: now)),
            "state_age": seconds(changed.duration(to: now)), "reduced_motion": still,
        ]
        guard let json = try? JSONSerialization.data(withJSONObject: frame) else { return nil }
        var pixels = Data(count: size * size * 4)
        let done = pixels.withUnsafeMutableBytes { out in
            json.withUnsafeBytes { input in
                library.render(handle, input.bindMemory(to: UInt8.self).baseAddress, json.count, out.bindMemory(to: UInt8.self).baseAddress, out.count, &error)
            }
        }
        guard done == 1, let provider = CGDataProvider(data: pixels as CFData) else { return nil }
        return CGImage(width: size, height: size, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: size * 4, space: CGColorSpaceCreateDeviceRGB(),
                       bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.premultipliedLast.rawValue).union(.byteOrder32Big),
                       provider: provider, decode: nil, shouldInterpolate: true, intent: .defaultIntent)
    }

    private func seconds(_ d: Duration) -> Double { Double(d.components.seconds) + Double(d.components.attoseconds) / 1e18 }
}
