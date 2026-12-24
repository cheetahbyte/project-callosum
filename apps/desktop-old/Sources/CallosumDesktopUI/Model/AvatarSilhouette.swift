import AppKit
import BotMascot
import CallosumKit

/// An avatar's outline and eyes in the mascot's 100 × 100 space, y down.
struct AvatarSilhouette {
    let outline: CGPath
    let eyes: [CGRect]

    init(_ avatar: AssistantAvatar?) {
        if let avatar, avatar.version != nil, let body = avatar.body, let at = avatar.eyes,
           let path = MascotPath.parse(body.path) {
            // Merged, so that stroking draws no lines where parts of the body overlap.
            outline = path.normalized(using: .winding)
            let size = CGSize(width: 4 * at.scale, height: 11 * at.scale)
            eyes = [-0.5, 0.5].map {
                CGRect(origin: CGPoint(x: at.x + $0 * at.spacing - size.width / 2, y: at.y - size.height / 2), size: size)
            }
            return
        }
        let selected = avatar.flatMap { try? BotSilhouette(shape: $0.mascotShape) }
        if let silhouette = selected ?? (try? BotSilhouette(shape: "chat")) {
            outline = silhouette.outline
            eyes = silhouette.eyes
        } else {
            // Keep the menu accessible even if the native renderer is unavailable.
            outline = CGPath(ellipseIn: CGRect(x: 10, y: 10, width: 80, height: 80), transform: nil)
            eyes = []
        }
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
