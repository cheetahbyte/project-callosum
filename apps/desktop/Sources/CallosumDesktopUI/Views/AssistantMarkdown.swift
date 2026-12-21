import AppKit
import SwiftUI

/// Selectable, local-only rendering of an assistant's answer, including partial answers.
struct AssistantMarkdown: View {
    private let source: String
    private let document: AssistantMarkdownDocument

    init(_ source: String) {
        self.source = source
        document = AssistantMarkdownDocument(source)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(document.blocks.indices, id: \.self) { index in
                block(document.blocks[index], first: index == 0)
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

    @ViewBuilder private func block(_ block: AssistantMarkdownDocument.Block, first: Bool) -> some View {
        switch block {
        case let .literal(source):
            Text(verbatim: source)
        case let .prose(text):
            richText(text)
        case let .heading(level, text):
            richText(text)
                .font(.system(size: level == 1 ? 24 : level == 2 ? 20 : 16, weight: .semibold))
                .accessibilityAddTraits(.isHeader)
                .padding(.top, first ? 0 : 6)
                .padding(.bottom, 4)
        case let .listItem(indent, marker, text):
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(verbatim: marker)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
                    .fixedSize(horizontal: true, vertical: false)
                    .frame(minWidth: 18, alignment: .trailing)
                richText(text)
            }
            .padding(.leading, CGFloat(min(indent, 16)) * 4)
            .padding(.vertical, 2)
        case let .gap(lines):
            Spacer(minLength: 0)
                .frame(height: CGFloat(lines) * 10)
                .accessibilityHidden(true)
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
