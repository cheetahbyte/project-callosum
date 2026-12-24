import SwiftUI

/// The Markdown agents write: paragraphs, headings, lists and code.
struct Markdown: View {
    let text: String

    private enum Block {
        case prose(String), heading(String), code(String)
        case item(marker: String, depth: Int, text: String)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(blocks.enumerated()), id: \.offset) { _, block in view(block) }
        }.tint(.callosum)
    }

    @ViewBuilder private func view(_ block: Block) -> some View {
        switch block {
        case .prose(let text): Text(inline(text)).textSelection(.enabled)
        case .heading(let text): Text(inline(text)).font(.headline).textSelection(.enabled).padding(.top, 4)
        case .code(let text):
            ScrollView(.horizontal) { Text(text).font(.footnote.monospaced()).textSelection(.enabled).padding(12) }
                .scrollIndicators(.hidden).scrollBounceBehavior(.basedOnSize)
                .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 12))
        case .item(let marker, let depth, let text):
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(marker).foregroundStyle(.secondary).monospacedDigit()
                Text(inline(text)).textSelection(.enabled)
            }.padding(.leading, CGFloat(depth) * 16)
        }
    }

    private var blocks: [Block] {
        var out: [Block] = []
        var lines: [String] = []
        var code = false
        func close() {
            let text = lines.joined(separator: "\n")
            if code { out.append(.code(text)) } else if !text.isEmpty { out.append(.prose(text)) }
            lines = []
        }
        for line in text.split(separator: "\n", omittingEmptySubsequences: false).map(String.init) {
            let content = line.trimmingCharacters(in: .whitespaces)
            if content.hasPrefix("```") {
                close()
                code.toggle()
            } else if code {
                lines.append(line)
            } else if content.isEmpty {
                close()
            } else if let heading = content.wholeMatch(of: ##/#{1,6}\s+(.*)/##) {
                close()
                out.append(.heading(String(heading.1)))
            } else if let item = line.wholeMatch(of: #/(\s*)([-*+]|\d+[.)])\s+(.*)/#) {
                close()
                let marker = String(item.2)
                out.append(.item(marker: "-*+".contains(marker) ? "•" : marker, depth: item.1.count / 2, text: String(item.3)))
            } else {
                lines.append(line)
            }
        }
        if !code || !lines.isEmpty { close() }
        return out
    }

    private func inline(_ text: String) -> AttributedString {
        (try? AttributedString(markdown: text, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(text)
    }
}
