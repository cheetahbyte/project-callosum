import AppKit
import CallosumKit

/// An avatar's outline and eyes in the mascot's 100 × 100 space, y down.
struct AvatarSilhouette {
    let outline: CGPath
    let eyes: [CGRect]

    /// Custom avatars carry their geometry. Built-in ones are known only to the
    /// renderer, so they share the shape of the default avatar.
    init(_ avatar: AssistantAvatar?) {
        if let avatar, let body = avatar.body, let eyes = avatar.eyes, let outline = Self.path(body.path) {
            self.outline = outline
            self.eyes = Self.eyes(x: eyes.x, y: eyes.y, spacing: eyes.spacing, scale: eyes.scale)
        } else {
            // bot-mascot's "chat" example.
            outline = Self.path("""
                M28 14L72 14C82 14 90 22 90 32L90 54C90 64 82 72 72 72L42 72L25 86C23.5 87.3 21.5 86 22.3 84\
                L27 71.5C17 70 10 63 10 54L10 32C10 22 18 14 28 14Z
                """) ?? CGPath(ellipseIn: CGRect(x: 10, y: 10, width: 80, height: 80), transform: nil)
            eyes = Self.eyes(x: 50, y: 42, spacing: 18, scale: 1.25)
        }
    }

    private static func eyes(x: Double, y: Double, spacing: Double, scale: Double) -> [CGRect] {
        // Larger than the mascot's, to survive at menu bar size.
        let size = CGSize(width: 8 * scale, height: 13 * scale)
        return [-0.5, 0.5].map { side in
            CGRect(x: x + side * max(spacing, size.width * 1.8) - size.width / 2, y: y - size.height / 2,
                   width: size.width, height: size.height)
        }
    }

    /// Parses the absolute M, L, Q, C and Z commands that custom avatars may use.
    static func path(_ source: String) -> CGPath? {
        let path = CGMutablePath()
        for match in source.matches(of: /([A-Za-z])([^A-Za-z]*(?:[eE][-+]?\d[^A-Za-z]*)*)/) {
            let values = match.2.matches(of: /[-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?/).compactMap { Double($0.0) }
            guard values.count.isMultiple(of: 2), values.allSatisfy(\.isFinite) else { return nil }
            let points = stride(from: 0, to: values.count, by: 2).map { CGPoint(x: values[$0], y: values[$0 + 1]) }
            let command = match.1
            if command != "M", path.isEmpty { return nil }
            switch command {
            case "M":
                guard let first = points.first else { return nil }
                path.move(to: first)
                points.dropFirst().forEach { path.addLine(to: $0) }
            case "L":
                guard !points.isEmpty else { return nil }
                points.forEach { path.addLine(to: $0) }
            case "Q":
                guard !points.isEmpty, points.count.isMultiple(of: 2) else { return nil }
                for i in stride(from: 0, to: points.count, by: 2) {
                    path.addQuadCurve(to: points[i + 1], control: points[i])
                }
            case "C":
                guard !points.isEmpty, points.count.isMultiple(of: 3) else { return nil }
                for i in stride(from: 0, to: points.count, by: 3) {
                    path.addCurve(to: points[i + 2], control1: points[i], control2: points[i + 1])
                }
            case "Z":
                guard points.isEmpty else { return nil }
                path.closeSubpath()
            default: return nil
            }
        }
        return path.isEmpty ? nil : path
    }

    /// A template image, or with unread replies one that draws its own colors for the badge.
    func menuBarImage(unread: Int = 0) -> NSImage {
        let side: CGFloat = 18, line: CGFloat = 1.4
        let badge = unread == 0 ? nil : NSAttributedString(string: unread > 9 ? "9+" : "\(unread)", attributes: [
            .font: NSFont.systemFont(ofSize: 9, weight: .bold), .foregroundColor: NSColor.white,
        ])
        let box = outline.boundingBoxOfPath
        let scale = (side - line - 0.6) / max(box.width, box.height, 1)
        let size = NSSize(width: badge == nil ? side : side + 6, height: side)
        let image = NSImage(size: size, flipped: true) { _ in
            guard let context = NSGraphicsContext.current?.cgContext else { return false }
            NSColor.labelColor.set()
            context.saveGState()
            context.translateBy(x: side / 2, y: side / 2)
            context.scaleBy(x: scale, y: scale)
            context.translateBy(x: -box.midX, y: -box.midY)
            context.setLineWidth(line / scale)
            context.setLineJoin(.round)
            context.addPath(outline)
            context.strokePath()
            for eye in eyes { context.fillEllipse(in: eye) }
            context.restoreGState()
            if let badge {
                let text = badge.size()
                let width = max(12, text.width + 5)
                let pill = CGRect(x: size.width - width, y: 0, width: width, height: 12)
                context.setBlendMode(.clear)
                NSBezierPath(roundedRect: pill.insetBy(dx: -1, dy: -1), xRadius: 7, yRadius: 7).fill()
                context.setBlendMode(.normal)
                NSColor.systemBlue.setFill()
                NSBezierPath(roundedRect: pill, xRadius: 6, yRadius: 6).fill()
                badge.draw(at: CGPoint(x: pill.midX - text.width / 2, y: pill.midY - text.height / 2))
            }
            return true
        }
        image.isTemplate = badge == nil
        return image
    }
}
