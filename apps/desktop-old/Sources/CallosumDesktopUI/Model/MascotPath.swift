import CoreGraphics
import Foundation

/// Reads the body path of a Bot Mascot v2 definition, which `BotSilhouette` does not accept yet.
/// Same grammar as the renderer: absolute and relative M L H V C S Q T A Z. Nil if malformed.
enum MascotPath {
    private static let argumentCounts: [Character: Int] = ["M": 2, "L": 2, "H": 1, "V": 1, "C": 6, "S": 4, "Q": 4, "T": 2, "A": 7]

    static func parse(_ source: String) -> CGPath? {
        let path = CGMutablePath()
        var rest = source[...]
        var command: Character?
        var open = false
        var start = CGPoint.zero, at = CGPoint.zero
        // The last control point, which S and T mirror.
        var cubic: CGPoint?, quad: CGPoint?

        while true {
            rest = rest.drop { $0.isWhitespace || $0 == "," }
            guard let next = rest.first else { break }
            if next.isLetter {
                command = next
                rest.removeFirst()
                if next == "Z" || next == "z" {
                    guard open else { return nil }
                    path.closeSubpath()
                    (at, open, cubic, quad) = (start, false, nil, nil)
                    continue
                }
            }
            guard let current = command, let count = argumentCounts[Character(current.uppercased())],
                  !path.isEmpty || current.uppercased() == "M" else { return nil }
            var n: [CGFloat] = []
            while n.count < count {
                guard let value = number(&rest) else { return nil }
                n.append(value)
            }
            let origin = current.isLowercase ? at : .zero
            func point(_ i: Int) -> CGPoint { CGPoint(x: n[i] + origin.x, y: n[i + 1] + origin.y) }
            func mirrored(_ control: CGPoint?) -> CGPoint {
                control.map { CGPoint(x: 2 * at.x - $0.x, y: 2 * at.y - $0.y) } ?? at
            }
            var end = count >= 2 ? point(count - 2) : at
            var nextCubic: CGPoint?, nextQuad: CGPoint?
            switch current.uppercased() {
            case "M":
                if open { path.closeSubpath() }
                path.move(to: end)
                (start, open) = (end, true)
                command = current == "m" ? "l" : "L"
            case "H":
                end.x = n[0] + origin.x
                path.addLine(to: end)
            case "V":
                end.y = n[0] + origin.y
                path.addLine(to: end)
            case "C", "S":
                let first = count == 6 ? point(0) : mirrored(cubic), second = point(count - 4)
                path.addCurve(to: end, control1: first, control2: second)
                nextCubic = second
            case "Q", "T":
                let control = count == 4 ? point(0) : mirrored(quad)
                path.addQuadCurve(to: end, control: control)
                nextQuad = control
            case "A":
                guard n[0] >= 0, n[1] >= 0, [0, 1].contains(n[3]), [0, 1].contains(n[4]) else { return nil }
                addArc(to: path, from: at, to: end, radii: CGSize(width: n[0], height: n[1]),
                       rotation: n[2] * .pi / 180, large: n[3] == 1, sweep: n[4] == 1)
            default:
                path.addLine(to: end)
            }
            (at, cubic, quad) = (end, nextCubic, nextQuad)
        }
        if open { path.closeSubpath() }
        return path.isEmpty ? nil : path
    }

    private static func number(_ rest: inout Substring) -> CGFloat? {
        rest = rest.drop { $0.isWhitespace || $0 == "," }
        guard let match = rest.prefixMatch(of: /[+\-]?([0-9]+\.?[0-9]*|\.[0-9]+)([eE][+\-]?[0-9]+)?/),
              let value = Double(match.0), value.isFinite else { return nil }
        rest = rest[match.range.upperBound...]
        return value
    }

    /// SVG gives an arc by its end points. Find its center where the ellipse is a unit circle.
    private static func addArc(to path: CGMutablePath, from: CGPoint, to end: CGPoint, radii: CGSize,
                               rotation: CGFloat, large: Bool, sweep: Bool) {
        guard from != end else { return }
        guard radii.width > 0, radii.height > 0 else { return path.addLine(to: end) }
        var ellipse = CGAffineTransform(rotationAngle: rotation).scaledBy(x: radii.width, y: radii.height)
        var a = from.applying(ellipse.inverted()), b = end.applying(ellipse.inverted())
        let half = hypot(b.x - a.x, b.y - a.y) / 2
        if half > 1 {
            // Radii too small to reach grow until they do.
            ellipse = ellipse.scaledBy(x: half, y: half)
            a = from.applying(ellipse.inverted())
            b = end.applying(ellipse.inverted())
        }
        let reach = min(half, 1)
        let offset = (1 - reach * reach).squareRoot() / reach * (large == sweep ? -1 : 1) / 2
        let center = CGPoint(x: (a.x + b.x) / 2 - offset * (b.y - a.y), y: (a.y + b.y) / 2 + offset * (b.x - a.x))
        let first = atan2(a.y - center.y, a.x - center.x)
        var turn = atan2(b.y - center.y, b.x - center.x) - first
        if sweep, turn < 0 { turn += 2 * .pi }
        if !sweep, turn > 0 { turn -= 2 * .pi }
        path.addRelativeArc(center: center, radius: 1, startAngle: first, delta: turn, transform: ellipse)
    }
}
