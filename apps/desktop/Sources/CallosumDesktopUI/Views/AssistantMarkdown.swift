import AppKit
import SwiftUI

/// Selectable, local-only rendering of an assistant's answer, including partial answers.
struct AssistantMarkdown: View {
    private let source: String
    let regions: [Region]

    init(_ source: String) {
        self.source = source
        regions = Self.selectionRegions(AssistantMarkdownDocument(source))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(regions.indices, id: \.self) { index in
                block(regions[index])
            }
        }
        .font(.system(size: 15))
        .lineSpacing(5)
        .frame(maxWidth: .infinity, alignment: .leading)
        .textSelection(.enabled)
        .environment(\.openURL, OpenURLAction { url in
            AssistantMarkdownDocument.allowsLink(url) ? .systemAction : .discarded
        })
        .contextMenu {
            Button("Copy Original Answer") { copy(source) }
        }
    }

    enum Region {
        case text(AttributedString)
        case code(String?, String)
        case table([AssistantMarkdownDocument.ColumnAlignment], [AttributedString], [[AttributedString]])
    }

    // Only independently scrolling surfaces need their own selection boundary.
    private static func selectionRegions(_ document: AssistantMarkdownDocument) -> [Region] {
        var regions: [Region] = []
        var text = AttributedString()
        var gap = 0
        func flush() {
            if !text.characters.isEmpty { regions.append(.text(text)) }
            text = AttributedString()
            gap = 0
        }
        func append(_ part: AttributedString) {
            if !text.characters.isEmpty {
                text.append(AttributedString(String(repeating: "\n", count: gap + 1)))
            }
            gap = 0
            text.append(part)
        }
        for block in document.blocks {
            switch block {
            case let .literal(source): append(AttributedString(source))
            case let .prose(value): append(value)
            case let .gap(lines): gap = lines
            case let .heading(level, value):
                var heading = value
                heading.font = Font.system(size: level == 1 ? 24 : level == 2 ? 20 : 16, weight: .semibold)
                heading.accessibilityHeadingLevel = .init(rawValue: level) ?? .unspecified
                append(heading)
            case let .listItem(indent, marker, value):
                var prefix = AttributedString(String(repeating: " ", count: min(indent, 16)) + marker + " ")
                prefix.foregroundColor = Color.secondary
                append(prefix + value)
            case let .code(language, contents):
                flush()
                regions.append(.code(language, contents))
            case let .table(columns, header, rows):
                flush()
                regions.append(.table(columns, header, rows))
            }
        }
        flush()
        return regions
    }

    @ViewBuilder private func block(_ region: Region) -> some View {
        switch region {
        case let .text(text):
            richText(text)
        case let .code(language, contents):
            codeBlock(language: language, contents: contents)
                .padding(.vertical, 5)
        case let .table(columns, header, rows):
            table(columns: columns, header: header, rows: rows)
                .padding(.vertical, 5)
        }
    }

    private func richText(_ value: AttributedString) -> Text {
        var styled = value
        for run in value.runs where run.inlinePresentationIntent?.contains(.code) == true {
            styled[run.range].font = .system(size: 13, weight: .medium, design: .monospaced)
        }
        return Text(styled)
    }

    private func codeBlock(language: String?, contents: String) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 12) {
                Text(verbatim: language ?? "Code")
                    .font(.system(size: 11, weight: .medium, design: .monospaced))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Spacer(minLength: 0)
                Button {
                    copy(contents)
                } label: {
                    Label("Copy", systemImage: "document.on.document")
                        .font(.system(size: 11, weight: .medium))
                }
                .buttonStyle(.borderless)
                .accessibilityLabel("Copy Code")
                .help("Copy Code")
                .disabled(contents.isEmpty)
            }
            .padding(.horizontal, 12)
            .frame(minHeight: 32)
            .background(.quaternary.opacity(0.5))
            Divider()
            ScrollView(.horizontal) {
                Text(verbatim: contents)
                    .font(.system(size: 13, design: .monospaced))
                    .lineSpacing(3)
                    .fixedSize()
                    .padding(12)
            }
        }
        .background(.quaternary.opacity(0.4))
        .modifier(MarkdownSurface())
    }

    private func table(
        columns: [AssistantMarkdownDocument.ColumnAlignment], header: [AttributedString], rows: [[AttributedString]]
    ) -> some View {
        ScrollView(.horizontal) {
            Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
                tableRow(header, columns: columns, header: true)
                ForEach(rows.indices, id: \.self) { index in
                    Divider().gridCellUnsizedAxes(.horizontal)
                    tableRow(rows[index], columns: columns, header: false)
                }
            }
        }
        .modifier(MarkdownSurface())
    }

    private func tableRow(
        _ cells: [AttributedString], columns: [AssistantMarkdownDocument.ColumnAlignment], header: Bool
    ) -> some View {
        GridRow(alignment: .top) {
            ForEach(cells.indices, id: \.self) { index in
                let (alignment, textAlignment): (Alignment, TextAlignment) = switch columns[index] {
                case .leading: (.leading, .leading)
                case .center: (.center, .center)
                case .trailing: (.trailing, .trailing)
                }
                let cell = richText(cells[index])
                    .font(.system(size: 13, weight: header ? .semibold : .regular))
                    .multilineTextAlignment(textAlignment)
                    .lineSpacing(3)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .frame(minWidth: 80, maxWidth: 280, alignment: alignment)
                if header {
                    cell.gridColumnAlignment(alignment.horizontal)
                        .accessibilityAddTraits(.isHeader)
                } else {
                    cell
                }
            }
        }
    }

    private func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}

private struct MarkdownSurface: ViewModifier {
    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: 8)
        content
            .clipShape(shape)
            .overlay { shape.strokeBorder(.quaternary) }
    }
}
