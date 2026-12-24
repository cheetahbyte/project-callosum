import CallosumKit
import SwiftUI

struct RunDetail: View {
    let model: AppModel
    let id: String

    var body: some View {
        Group {
            if model.callosum == nil {
                CallosumMissingView(model: model)
            } else {
                switch model.run {
                case .idle, .loading:
                    LoadingView(title: "Loading run\u{2026}")
                case .failed(let message):
                    FailureView(title: "Could Not Show Run", message: message) { model.selectDetail(.run(id)) }
                case .loaded(let record):
                    ScrollView {
                        RunRecordView(model: model, record: record)
                            .frame(maxWidth: 720, alignment: .leading)
                            .padding(24)
                            .frame(maxWidth: .infinity)
                    }
                }
            }
        }
    }
}

private struct RunRecordView: View {
    let model: AppModel
    let record: RunRecord

    var body: some View {
        VStack(alignment: .leading, spacing: 20) {
            header
            if record.isIncomplete {
                Label {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Incomplete record").fontWeight(.semibold)
                        Text("The run has no terminal outcome and no recovery decision yet. It is neither a failure nor a success.")
                            .font(.callout).foregroundStyle(.secondary)
                    }
                } icon: {
                    Image(systemName: "doc.badge.ellipsis")
                }
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .modifier(DetailBox())
            }
            if !record.requests.isEmpty { requests }
            if !record.operations.isEmpty { operations }
            if !record.calls.isEmpty { calls }
            if !record.changes.isEmpty { changes }
            if let recovery = record.recovery { recoveryView(recovery) }
        }
    }

    private var header: some View {
        Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 14, verticalSpacing: 6) {
            fact("Run") { Text(record.runID).monospaced().textSelection(.enabled) }
            fact("Conversation") {
                if record.conversationID.isEmpty { notReported } else {
                    Button(record.conversationID) { model.openConversation(record.conversationID) }
                        .buttonStyle(.link).monospaced()
                }
            }
            fact("Status") { Badge(text: record.status) }
            if !record.state.isEmpty && record.state != record.status {
                fact("Last stored state") { Text(record.state).foregroundStyle(.secondary) }
            }
            fact("Upstream") {
                if record.upstream.isEmpty { notReported } else { Text(record.upstream).textSelection(.enabled) }
            }
            fact("Model") {
                if record.model.isEmpty { notReported } else { Text(record.model).textSelection(.enabled) }
            }
            fact("Tools") { Text(record.tools ? "agent" : "text-only") }
            if let grant = record.legacyGrant {
                fact("Legacy grant (history only)") { Text(grant.mode) }
            }
            fact("Started") { Text(record.startedAt.formatted(date: .abbreviated, time: .standard)).monospacedDigit() }
            if let finished = record.finishedAt {
                fact("Finished") { Text(finished.formatted(date: .abbreviated, time: .standard)).monospacedDigit() }
            }
            if !record.followsRunID.isEmpty {
                fact("Follows") {
                    Button(record.followsRunID) { model.openRun(record.followsRunID) }.buttonStyle(.link).monospaced()
                }
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(DetailBox())
    }

    private func fact(_ label: String, @ViewBuilder _ value: () -> some View) -> some View {
        GridRow {
            Text(label).foregroundStyle(.secondary).gridColumnAlignment(.trailing)
            value()
        }
    }

    private var notReported: some View { Text("not reported").foregroundStyle(.tertiary) }

    private var requests: some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionHeader(title: "Requests", count: record.requests.count)
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 16, verticalSpacing: 4) {
                GridRow {
                    ForEach(["#", "Outcome", "Finish", "Input", "Output", "Cache read", "Cache write"], id: \.self) {
                        Text($0).font(.caption).foregroundStyle(.secondary)
                    }
                }
                Divider()
                ForEach(record.requests, id: \.id) { request in
                    GridRow {
                        Text(String(request.number))
                        Text(request.outcome)
                        Text(request.finishReason.isEmpty ? "\u{2014}" : request.finishReason)
                        tokens(request.inputTokens)
                        tokens(request.outputTokens)
                        tokens(request.cacheRead)
                        tokens(request.cacheWrite)
                    }
                    .help(request.id)
                }
            }
            .monospacedDigit()
        }
    }

    private func tokens(_ count: Int64?) -> some View {
        Text(formatTokens(count))
            .foregroundStyle(count == nil ? .tertiary : .primary)
            .gridColumnAlignment(.trailing)
            .help(count == nil ? "not reported" : "")
            .accessibilityLabel(count == nil ? "not reported" : formatTokens(count))
    }

    private var operations: some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionHeader(title: "Operations", count: record.operations.count)
            ForEach(record.operations, id: \.id) { operation in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Image(systemName: activityIcon(operation.tool)).foregroundStyle(.secondary).frame(width: 16)
                        .accessibilityHidden(true)
                    Text(operation.tool).fontWeight(.medium)
                    Text(operation.decision).foregroundStyle(.secondary)
                    if operation.isEffectUnknown {
                        EffectUnknownBadge()
                    } else {
                        if !operation.outcome.isEmpty { Badge(text: operation.outcome) }
                        if !operation.effect.isEmpty {
                            Text("effect \(operation.effect)").font(.caption).foregroundStyle(.secondary)
                        }
                    }
                    if !operation.shellStatus.isEmpty {
                        Text("shell \(operation.shellStatus)").font(.caption).foregroundStyle(.secondary)
                    }
                    if let code = operation.exitCode { Text("exit \(code)").font(.caption).foregroundStyle(.secondary).monospacedDigit() }
                    Spacer()
                    Text(operation.id).font(.caption.monospaced()).foregroundStyle(.tertiary)
                }
            }
        }
    }

    private var calls: some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionHeader(title: "Calls", count: record.calls.count)
            ForEach(Array(record.calls.enumerated()), id: \.offset) { _, call in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(call.position >= 0 ? String(UInt(call.position) + 1) : "—").monospacedDigit().foregroundStyle(.tertiary)
                    Image(systemName: activityIcon(call.tool)).foregroundStyle(.secondary).frame(width: 16)
                        .accessibilityHidden(true)
                    Text(call.tool).fontWeight(.medium)
                    if call.state == "unknown" { EffectUnknownBadge() } else { Badge(text: call.state) }
                    if !call.path.isEmpty { Text(call.path).font(.system(size: 12, design: .monospaced)).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle) }
                    Spacer()
                }
            }
        }
    }

    private var changes: some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionHeader(title: "Changes", count: record.changes.count)
            ForEach(Array(record.changes.enumerated()), id: \.offset) { _, change in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Badge(text: change.created ? "created" : "modified")
                    Text(change.path).monospaced().textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                    Spacer()
                    Text("\(change.before.map(digestLabel) ?? "absent") \u{2192} \(digestLabel(change.after))")
                        .font(.caption.monospaced()).foregroundStyle(.tertiary).lineLimit(1).truncationMode(.middle)
                }
            }
        }
    }

    private func digestLabel(_ digest: FileDigest) -> String {
        "sha256:\(digest.sha256)/\(digest.size)"
    }

    private func recoveryView(_ recovery: RunRecord.Recovery) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionHeader(title: "Recovery")
            HStack(spacing: 12) {
                Badge(text: recovery.disposition)
                count("confirmed", recovery.confirmed)
                count("unknown", recovery.unknown)
                count("not started", recovery.notStarted)
            }
        }
    }

    private func count(_ label: String, _ value: Int) -> some View {
        Text("\(value) \(label)").monospacedDigit().foregroundStyle(.secondary)
    }
}
