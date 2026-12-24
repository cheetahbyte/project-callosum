package com.github.cheetahbyte.project_callosum.apps.android.native_

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.Color
import org.json.JSONArray
import org.json.JSONObject
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.temporal.ChronoUnit
import java.util.Locale

enum class Phase(val wire: String) {
    UNPAIRED("unpaired"),
    CONNECTING("connecting"),
    READY("ready"),
    OFFLINE("offline"),
    REFUSED("refused");

    companion object {
        fun from(value: String): Phase = entries.firstOrNull { it.wire == value } ?: CONNECTING
    }
}

enum class ChatState(val wire: String) {
    NONE(""),
    IDLE("idle"),
    WAITING("waiting"),
    WORKING("working"),
    FAILED("failed"),
    DONE("done");

    companion object {
        fun from(value: String): ChatState = entries.firstOrNull { it.wire == value } ?: NONE
    }
}

enum class MessageKind(val wire: String) {
    DATE("date"),
    MINE("mine"),
    REPLY("reply"),
    WORK("work"),
    NOTE("note"),
    FAILURE("failure");

    companion object {
        fun from(value: String): MessageKind = entries.firstOrNull { it.wire == value } ?: REPLY
    }
}

data class Assistant(
    val id: String,
    val name: String,
)

data class Look(
    val bubble: String,
    val ink: String,
    val mascot: String,
)

data class Chat(
    val id: String,
    val title: String,
    val project: String,
    val assistant: String,
    val state: ChatState,
    val preview: String,
    val updated: Instant?,
)

data class Message(
    val id: String,
    val kind: MessageKind,
    val text: String,
    val detail: String,
    val chat: String,
    val state: ChatState,
    val at: Instant?,
)

data class QuestionOption(
    val id: String,
    val label: String,
    val preview: String?,
)

data class Question(
    val id: String,
    val question: String,
    val options: List<QuestionOption>,
    val recommended: String?,
    val reason: String?,
    val project: String?,
    val sending: Boolean,
    val problem: String,
)

data class OpenChat(
    val id: String,
    val loading: Boolean,
    val messages: List<Message>,
    val working: Boolean,
    val stopping: Boolean,
    val activity: String,
    val questions: List<Question>,
    val canSend: Boolean,
    val problem: String,
    val unsent: String,
)

data class UpdateInfo(
    val current: String = "",
    val status: String = "idle",
    val version: String = "",
    val notes: String = "",
    val progress: Float = 0f,
    val problem: String = "",
)

data class AppState(
    val phase: Phase = Phase.CONNECTING,
    val host: String = "",
    val problem: String = "",
    val outdated: Boolean = false,
    val looks: Map<String, Look> = emptyMap(),
    val assistants: List<Assistant> = emptyList(),
    val chats: List<Chat> = emptyList(),
    val open: OpenChat? = null,
    val update: UpdateInfo = UpdateInfo(),
)

class CallosumStore {
    var state by mutableStateOf(AppState())
        private set

    val path = mutableStateListOf<String>()

    private var actionListener: ((String) -> Unit)? = null
    private var attached = false
    private var sentShown = false

    fun setActionListener(listener: (String) -> Unit) {
        actionListener = listener
        maybeEmitShown()
    }

    fun onAttached() {
        attached = true
        maybeEmitShown()
    }

    private fun maybeEmitShown() {
        if (attached && actionListener != null && !sentShown) {
            sentShown = true
            act("shown")
        }
    }

    fun take(json: String) {
        val next = parseAppState(json)
        state = next
        if (next.phase == Phase.UNPAIRED && path.isNotEmpty()) {
            path.clear()
        }
    }

    fun openChat(id: String) {
        if (path.lastOrNull() == id) return
        path.add(id)
        act("open", mapOf("chat" to id))
    }

    fun popChat() {
        if (path.isEmpty()) return
        path.removeAt(path.lastIndex)
        val top = path.lastOrNull()
        if (top != null) {
            act("open", mapOf("chat" to top))
        } else {
            act("close")
        }
    }

    fun act(action: String, details: Map<String, String> = emptyMap()) {
        val payload = JSONObject()
        for ((k, v) in details) {
            payload.put(k, v)
        }
        payload.put("do", action)
        actionListener?.invoke(payload.toString())
    }

    fun chat(id: String): Chat? = state.chats.firstOrNull { it.id == id }
    fun assistant(id: String): Assistant? = state.assistants.firstOrNull { it.id == id }
    fun look(assistantId: String): Look? = state.looks[assistantId]
    fun tint(assistantId: String, fallback: Color): Color =
        state.looks[assistantId]?.bubble?.let(::parseHexColor) ?: fallback

    fun ink(assistantId: String, fallback: Color): Color =
        state.looks[assistantId]?.ink?.let(::parseHexColor) ?: fallback
}

fun parseHexColor(hex: String): Color? {
    val clean = hex.trim().removePrefix("#")
    if (clean.length != 6) return null
    val rgb = clean.toLongOrNull(16) ?: return null
    return Color(
        red = ((rgb shr 16) and 0xFF).toInt(),
        green = ((rgb shr 8) and 0xFF).toInt(),
        blue = (rgb and 0xFF).toInt(),
    )
}

fun parseAppState(raw: String): AppState {
    val obj = JSONObject(raw)
    val looksObj = obj.optJSONObject("looks")
    val looks = buildMap {
        if (looksObj != null) {
            val keys = looksObj.keys()
            while (keys.hasNext()) {
                val key = keys.next()
                val l = looksObj.optJSONObject(key) ?: continue
                put(
                    key,
                    Look(
                        bubble = l.optString("bubble", ""),
                        ink = l.optString("ink", ""),
                        mascot = l.optString("mascot", ""),
                    ),
                )
            }
        }
    }

    val assistants = obj.optJSONArray("assistants").toList { item ->
        Assistant(
            id = item.optString("id", ""),
            name = item.optString("name", ""),
        )
    }

    val chats = obj.optJSONArray("chats").toList { item ->
        Chat(
            id = item.optString("id", ""),
            title = item.optString("title", ""),
            project = item.optString("project", ""),
            assistant = item.optString("assistant", ""),
            state = ChatState.from(item.optString("state", "")),
            preview = item.optString("preview", ""),
            updated = parseInstant(item.optString("updated", "")),
        )
    }

    val openObj = obj.optJSONObject("open")
    val open = openObj?.let { o ->
        OpenChat(
            id = o.optString("id", ""),
            loading = o.optBoolean("loading", false),
            messages = o.optJSONArray("messages").toList { m ->
                Message(
                    id = m.optString("id", ""),
                    kind = MessageKind.from(m.optString("kind", "")),
                    text = m.optString("text", ""),
                    detail = m.optString("detail", ""),
                    chat = m.optString("chat", ""),
                    state = ChatState.from(m.optString("state", "")),
                    at = parseInstant(m.optString("at", "")),
                )
            },
            working = o.optBoolean("working", false),
            stopping = o.optBoolean("stopping", false),
            activity = o.optString("activity", ""),
            questions = o.optJSONArray("questions").toList { q ->
                Question(
                    id = q.optString("id", ""),
                    question = q.optString("question", ""),
                    options = q.optJSONArray("options").toList { opt ->
                        QuestionOption(
                            id = opt.optString("id", ""),
                            label = opt.optString("label", ""),
                            preview = opt.optString("preview", "").ifEmpty { null },
                        )
                    },
                    recommended = q.optString("recommended", "").ifEmpty { null },
                    reason = q.optString("reason", "").ifEmpty { null },
                    project = q.optString("project", "").ifEmpty { null },
                    sending = q.optBoolean("sending", false),
                    problem = q.optString("problem", ""),
                )
            },
            canSend = o.optBoolean("can_send", false),
            problem = o.optString("problem", ""),
            unsent = o.optString("unsent", ""),
        )
    }

    val updateObj = obj.optJSONObject("update")
    val update = if (updateObj != null) {
        UpdateInfo(
            current = updateObj.optString("current", ""),
            status = updateObj.optString("status", "idle"),
            version = updateObj.optString("version", ""),
            notes = updateObj.optString("notes", ""),
            progress = updateObj.optDouble("progress", 0.0).toFloat(),
            problem = updateObj.optString("problem", ""),
        )
    } else {
        UpdateInfo()
    }

    return AppState(
        phase = Phase.from(obj.optString("phase", "connecting")),
        host = obj.optString("host", ""),
        problem = obj.optString("problem", ""),
        outdated = obj.optBoolean("outdated", false),
        looks = looks,
        assistants = assistants,
        chats = chats,
        open = open,
        update = update,
    )
}

private inline fun <T> JSONArray?.toList(transform: (JSONObject) -> T): List<T> {
    if (this == null) return emptyList()
    return List(length()) { idx -> transform(getJSONObject(idx)) }
}

private fun parseInstant(raw: String): Instant? {
    if (raw.isBlank() || raw.startsWith("0001-01-01")) return null
    return runCatching { Instant.parse(raw) }.getOrNull()
}

private val timeFormatter: DateTimeFormatter = DateTimeFormatter.ofPattern("HH:mm", Locale.getDefault())
private val weekdayFormatter: DateTimeFormatter = DateTimeFormatter.ofPattern("EEEE", Locale.getDefault())
private val shortDateFormatter: DateTimeFormatter = DateTimeFormatter.ofPattern("d MMM", Locale.getDefault())
private val longDateFormatter: DateTimeFormatter = DateTimeFormatter.ofPattern("d MMMM", Locale.getDefault())

fun Instant?.shortLabel(): String {
    if (this == null || epochSecond <= 0) return ""
    val zone = ZoneId.systemDefault()
    val zoned = atZone(zone)
    val today = LocalDate.now(zone)
    val date = zoned.toLocalDate()
    return when {
        date == today -> timeFormatter.format(zoned)
        date == today.minusDays(1) -> "Yesterday"
        ChronoUnit.DAYS.between(date, today) in 0..5 -> weekdayFormatter.format(zoned)
        else -> shortDateFormatter.format(zoned)
    }
}

fun Instant?.longLabel(): String {
    if (this == null || epochSecond <= 0) return ""
    val zone = ZoneId.systemDefault()
    val zoned = atZone(zone)
    val today = LocalDate.now(zone)
    val date = zoned.toLocalDate()
    val time = timeFormatter.format(zoned)
    return when {
        date == today -> "Today $time"
        date == today.minusDays(1) -> "Yesterday $time"
        ChronoUnit.DAYS.between(date, today) in 0..5 -> "${weekdayFormatter.format(zoned)} $time"
        else -> "${longDateFormatter.format(zoned)} $time"
    }
}
