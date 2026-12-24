package com.github.cheetahbyte.project_callosum.apps.android.native_

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.ArrowUpward
import androidx.compose.material.icons.rounded.AttachFile
import androidx.compose.material.icons.rounded.CheckCircle
import androidx.compose.material.icons.rounded.ErrorOutline
import androidx.compose.material.icons.rounded.RadioButtonUnchecked
import androidx.compose.material.icons.rounded.Stop
import androidx.compose.material3.CenterAlignedTopAppBar
import androidx.compose.material3.CircularWavyProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.FilledTonalIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.LoadingIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@OptIn(ExperimentalMaterial3Api::class, ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun ChatScreen(
    store: CallosumStore,
    chatId: String,
) {
    BackHandler { store.popChat() }

    val state = store.state
    val chat = store.chat(chatId)
    val open = state.open?.takeIf { it.id == chatId }
    val isMain = chatId.startsWith("assistant:")
    val assistant = if (isMain) chat?.let { store.assistant(it.assistant) } else null
    val tint = if (isMain) {
        store.tint(chat?.assistant.orEmpty(), MaterialTheme.colorScheme.primary)
    } else {
        MaterialTheme.colorScheme.primary
    }
    val ink = if (isMain) {
        store.ink(chat?.assistant.orEmpty(), MaterialTheme.colorScheme.onPrimary)
    } else {
        MaterialTheme.colorScheme.onPrimary
    }
    val question = open?.questions?.firstOrNull()

    var draft by remember(chatId) { mutableStateOf("") }
    var choice by remember(question?.id) { mutableStateOf<String?>(null) }

    LaunchedEffect(open?.unsent) {
        val unsent = open?.unsent.orEmpty()
        if (unsent.isNotEmpty() && draft.isEmpty()) {
            draft = unsent
        }
    }

    val listState = rememberLazyListState()
    val itemCount = (open?.messages?.size ?: 0) +
        (if (open?.working == true && open.activity.isNotBlank()) 1 else 0) +
        (if (open?.problem?.isNotBlank() == true) 1 else 0)

    LaunchedEffect(chatId, itemCount) {
        if (itemCount > 0) {
            listState.animateScrollToItem(itemCount - 1)
        }
    }

    Scaffold(
        containerColor = MaterialTheme.colorScheme.surface,
        topBar = {
            CenterAlignedTopAppBar(
                navigationIcon = {
                    FilledTonalIconButton(
                        onClick = { store.popChat() },
                        modifier = Modifier.padding(start = 8.dp),
                    ) {
                        Icon(
                            imageVector = Icons.AutoMirrored.Rounded.ArrowBack,
                            contentDescription = "Back",
                        )
                    }
                },
                title = {
                    if (isMain) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            MascotView(
                                look = chat?.let { store.look(it.assistant) },
                                state = if (open?.working == true && question == null) ChatState.WORKING else ChatState.IDLE,
                                size = 38.dp,
                            )
                            Surface(
                                color = MaterialTheme.colorScheme.surfaceContainerHigh,
                                shape = CircleShape,
                            ) {
                                Text(
                                    text = chat?.title ?: "Chat",
                                    style = MaterialTheme.typography.titleSmall,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.padding(horizontal = 14.dp, vertical = 6.dp),
                                )
                            }
                        }
                    } else {
                        Column(horizontalAlignment = Alignment.CenterHorizontally) {
                            Text(
                                text = chat?.title ?: "Chat",
                                style = MaterialTheme.typography.titleMedium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            val project = chat?.project.orEmpty()
                            if (project.isNotBlank()) {
                                Text(
                                    text = project,
                                    style = MaterialTheme.typography.labelMedium,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                    }
                },
                colors = TopAppBarDefaults.topAppBarColors(
                    containerColor = MaterialTheme.colorScheme.surface,
                    scrolledContainerColor = MaterialTheme.colorScheme.surfaceContainer,
                ),
            )
        },
        bottomBar = {
            ChatBottomBar(
                chatTitle = chat?.title.orEmpty(),
                open = open,
                question = question,
                draft = draft,
                choice = choice,
                tint = tint,
                ink = ink,
                onDraftChange = { draft = it },
                onChoose = { optionId ->
                    draft = ""
                    choice = optionId
                },
                onSkip = { qId -> store.act("answer", mapOf("question" to qId)) },
                onStop = { store.act("stop") },
                onSend = {
                    val trimmed = draft.trim()
                    if (question != null) {
                        store.act(
                            "answer",
                            mapOf(
                                "question" to question.id,
                                "option" to (choice ?: ""),
                                "text" to trimmed,
                            ),
                        )
                    } else if (trimmed.isNotEmpty()) {
                        store.act("send", mapOf("text" to trimmed))
                    }
                    draft = ""
                },
            )
        },
    ) { innerPadding ->
        Box(
            modifier = Modifier
                .fillMaxSize()
                .padding(innerPadding),
        ) {
            if (open == null || open.loading) {
                LoadingIndicator(modifier = Modifier.align(Alignment.Center))
            } else if (open.messages.isEmpty() && assistant != null && !open.working) {
                Text(
                    text = "Say hello to ${assistant.name}.",
                    style = MaterialTheme.typography.bodyLarge,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.align(Alignment.Center),
                )
            } else {
                LazyColumn(
                    state = listState,
                    contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                    modifier = Modifier.fillMaxSize(),
                ) {
                    items(open.messages, key = { it.id }) { msg ->
                        MessageRow(
                            message = msg,
                            isMain = isMain,
                            tint = tint,
                            ink = ink,
                            store = store,
                        )
                    }
                    if (open.working && open.activity.isNotBlank()) {
                        item(key = "working-activity") {
                            WorkingActivityRow(activity = open.activity, isMain = isMain)
                        }
                    }
                    if (open.problem.isNotBlank()) {
                        item(key = "chat-problem") {
                            Surface(
                                color = MaterialTheme.colorScheme.errorContainer,
                                shape = RoundedCornerShape(18.dp),
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(top = 4.dp),
                            ) {
                                Row(
                                    modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Icon(
                                        imageVector = Icons.Rounded.ErrorOutline,
                                        contentDescription = null,
                                        tint = MaterialTheme.colorScheme.onErrorContainer,
                                        modifier = Modifier.size(18.dp),
                                    )
                                    Text(
                                        text = open.problem,
                                        style = MaterialTheme.typography.bodyMedium,
                                        color = MaterialTheme.colorScheme.onErrorContainer,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun MessageRow(
    message: Message,
    isMain: Boolean,
    tint: Color,
    ink: Color,
    store: CallosumStore,
) {
    when (message.kind) {
        MessageKind.DATE -> {
            val label = message.at.longLabel()
            if (label.isNotEmpty()) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 8.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    Surface(
                        color = MaterialTheme.colorScheme.surfaceContainerLow,
                        shape = CircleShape,
                    ) {
                        Text(
                            text = label,
                            style = MaterialTheme.typography.labelMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(horizontal = 12.dp, vertical = 5.dp),
                        )
                    }
                }
            }
        }
        MessageKind.MINE -> {
            val bubbleBg = if (isMain) tint else MaterialTheme.colorScheme.primaryContainer
            val bubbleFg = if (isMain) ink else MaterialTheme.colorScheme.onPrimaryContainer
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = 52.dp, top = 4.dp, bottom = 4.dp),
                horizontalAlignment = Alignment.End,
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Surface(
                    color = bubbleBg,
                    contentColor = bubbleFg,
                    shape = RoundedCornerShape(topStart = 24.dp, topEnd = 24.dp, bottomStart = 24.dp, bottomEnd = 6.dp),
                ) {
                    SelectionContainer {
                        Text(
                            text = message.text,
                            style = MaterialTheme.typography.bodyLarge,
                            modifier = Modifier.padding(horizontal = 16.dp, vertical = 11.dp),
                        )
                    }
                }
                if (message.detail.isNotBlank()) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Icon(
                            imageVector = Icons.Rounded.AttachFile,
                            contentDescription = null,
                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.size(14.dp),
                        )
                        Text(
                            text = message.detail,
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }
        }
        MessageKind.REPLY -> {
            if (isMain) {
                Surface(
                    color = MaterialTheme.colorScheme.surfaceContainerHigh,
                    contentColor = MaterialTheme.colorScheme.onSurface,
                    shape = RoundedCornerShape(topStart = 24.dp, topEnd = 24.dp, bottomStart = 6.dp, bottomEnd = 24.dp),
                    modifier = Modifier.padding(end = 28.dp),
                ) {
                    MarkdownView(
                        text = message.text,
                        modifier = Modifier.padding(horizontal = 16.dp, vertical = 11.dp),
                    )
                }
            } else {
                MarkdownView(
                    text = message.text,
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 2.dp),
                )
            }
        }
        MessageKind.NOTE -> {
            Text(
                text = message.text,
                style = MaterialTheme.typography.labelMedium,
                color = if (message.state == ChatState.FAILED) {
                    MaterialTheme.colorScheme.error
                } else {
                    MaterialTheme.colorScheme.onSurfaceVariant
                },
                modifier = Modifier.padding(top = 6.dp),
            )
        }
        MessageKind.FAILURE -> {
            Text(
                text = message.text,
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.error,
                modifier = Modifier.padding(vertical = 2.dp),
            )
        }
        MessageKind.WORK -> {
            val title = store.chat(message.chat)?.title?.ifBlank { message.text } ?: message.text
            Surface(
                color = MaterialTheme.colorScheme.secondaryContainer,
                contentColor = MaterialTheme.colorScheme.onSecondaryContainer,
                shape = RoundedCornerShape(22.dp),
                modifier = Modifier
                    .padding(end = 28.dp)
                    .clip(RoundedCornerShape(22.dp))
                    .clickable(enabled = message.chat.isNotBlank()) { store.openChat(message.chat) },
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Column(
                        modifier = Modifier.weight(1f, fill = false),
                        verticalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        Text(
                            text = title,
                            style = MaterialTheme.typography.titleSmall,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            text = "${message.text}, ${message.detail.lowercase()}",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSecondaryContainer.copy(alpha = 0.78f),
                        )
                    }
                    Icon(
                        imageVector = Icons.AutoMirrored.Rounded.KeyboardArrowRight,
                        contentDescription = null,
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
private fun WorkingActivityRow(activity: String, isMain: Boolean) {
    val content: @Composable () -> Unit = {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            CircularWavyProgressIndicator(
                modifier = Modifier.size(18.dp),
                color = MaterialTheme.colorScheme.primary,
            )
            AnimatedContent(targetState = activity, label = "activity") { label ->
                Text(
                    text = label,
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
    }

    if (isMain) {
        Surface(
            color = MaterialTheme.colorScheme.surfaceContainerHigh,
            shape = RoundedCornerShape(22.dp),
        ) {
            Box(modifier = Modifier.padding(horizontal = 16.dp, vertical = 11.dp)) {
                content()
            }
        }
    } else {
        Box(modifier = Modifier.padding(top = 6.dp)) {
            content()
        }
    }
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
private fun ChatBottomBar(
    chatTitle: String,
    open: OpenChat?,
    question: Question?,
    draft: String,
    choice: String?,
    tint: Color,
    ink: Color,
    onDraftChange: (String) -> Unit,
    onChoose: (String) -> Unit,
    onSkip: (String) -> Unit,
    onStop: () -> Unit,
    onSend: () -> Unit,
) {
    val trimmed = draft.trim()
    val ready = if (question != null) {
        !question.sending && (choice != null || trimmed.isNotEmpty())
    } else {
        trimmed.isNotEmpty()
    }
    val stops = question == null && trimmed.isEmpty() && open?.working == true && open.canSend

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .navigationBarsPadding()
            .imePadding()
            .padding(horizontal = 14.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        AnimatedVisibility(
            visible = question != null,
            enter = slideInVertically { it / 2 } + fadeIn(),
            exit = slideOutVertically { it / 2 } + fadeOut(),
        ) {
            if (question != null) {
                QuestionCard(
                    question = question,
                    choice = choice,
                    hasText = trimmed.isNotEmpty(),
                    tint = tint,
                    onChoose = onChoose,
                    onSkip = { onSkip(question.id) },
                )
            }
        }

        if (question != null || open?.canSend == true) {
            val actionEnabled = (ready || stops) && !(stops && open?.stopping == true)
            val buttonColor by animateColorAsState(
                targetValue = if (actionEnabled) tint else MaterialTheme.colorScheme.surfaceContainerHighest,
                animationSpec = MaterialTheme.motionScheme.fastEffectsSpec(),
                label = "sendBg",
            )
            val buttonInk by animateColorAsState(
                targetValue = if (actionEnabled) ink else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.5f),
                animationSpec = MaterialTheme.motionScheme.fastEffectsSpec(),
                label = "sendFg",
            )
            val buttonCorner by animateDpAsState(
                targetValue = if (stops) 14.dp else 24.dp,
                animationSpec = MaterialTheme.motionScheme.fastSpatialSpec(),
                label = "sendCorner",
            )

            Surface(
                color = MaterialTheme.colorScheme.surfaceContainerHighest,
                shape = RoundedCornerShape(28.dp),
                modifier = Modifier.fillMaxWidth(),
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(start = 18.dp, end = 6.dp, top = 6.dp, bottom = 6.dp),
                    verticalAlignment = Alignment.Bottom,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Box(
                        modifier = Modifier
                            .weight(1f)
                            .padding(vertical = 10.dp),
                        contentAlignment = Alignment.CenterStart,
                    ) {
                        if (draft.isEmpty()) {
                            Text(
                                text = if (question == null) "Message $chatTitle" else "Or write your own answer",
                                style = MaterialTheme.typography.bodyLarge,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        BasicTextField(
                            value = draft,
                            onValueChange = onDraftChange,
                            textStyle = MaterialTheme.typography.bodyLarge.copy(
                                color = MaterialTheme.colorScheme.onSurface,
                            ),
                            cursorBrush = SolidColor(tint),
                            maxLines = 5,
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }

                    Surface(
                        color = buttonColor,
                        contentColor = buttonInk,
                        shape = RoundedCornerShape(buttonCorner),
                        modifier = Modifier
                            .size(44.dp)
                            .clip(RoundedCornerShape(buttonCorner))
                            .clickable(enabled = actionEnabled) {
                                if (stops) onStop() else onSend()
                            },
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            AnimatedContent(targetState = stops, label = "sendIcon") { isStopping ->
                                Icon(
                                    imageVector = if (isStopping) Icons.Rounded.Stop else Icons.Rounded.ArrowUpward,
                                    contentDescription = if (isStopping) "Stop" else "Send",
                                    modifier = Modifier.size(22.dp),
                                )
                            }
                        }
                    }
                }
            }
        } else if (open?.loading == false) {
            Text(
                text = "Continue this chat on your computer.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier
                    .align(Alignment.CenterHorizontally)
                    .padding(vertical = 6.dp),
            )
        }
    }
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
private fun QuestionCard(
    question: Question,
    choice: String?,
    hasText: Boolean,
    tint: Color,
    onChoose: (String) -> Unit,
    onSkip: () -> Unit,
) {
    Surface(
        color = MaterialTheme.colorScheme.surfaceContainerHigh,
        shape = RoundedCornerShape(28.dp),
        tonalElevation = 2.dp,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = question.question,
                    style = MaterialTheme.typography.titleMedium,
                    color = MaterialTheme.colorScheme.onSurface,
                    modifier = Modifier.weight(1f),
                )
                Spacer(Modifier.width(8.dp))
                TextButton(
                    onClick = onSkip,
                    enabled = !question.sending,
                ) {
                    Text("Skip")
                }
            }

            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = 280.dp)
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                for (opt in question.options) {
                    val chosen = choice == opt.id && !hasText
                    val bg by animateColorAsState(
                        targetValue = if (chosen) tint.copy(alpha = 0.16f) else Color.Transparent,
                        animationSpec = MaterialTheme.motionScheme.fastEffectsSpec(),
                        label = "optBg",
                    )
                    val corner by animateDpAsState(
                        targetValue = if (chosen) 18.dp else 14.dp,
                        animationSpec = MaterialTheme.motionScheme.fastSpatialSpec(),
                        label = "optCorner",
                    )

                    Surface(
                        color = bg,
                        shape = RoundedCornerShape(corner),
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(corner))
                            .clickable(enabled = !question.sending) { onChoose(opt.id) },
                    ) {
                        Row(
                            modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                            verticalAlignment = Alignment.Top,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Icon(
                                imageVector = if (chosen) Icons.Rounded.CheckCircle else Icons.Rounded.RadioButtonUnchecked,
                                contentDescription = null,
                                tint = if (chosen) tint else MaterialTheme.colorScheme.onSurfaceVariant,
                                modifier = Modifier
                                    .padding(top = 1.dp)
                                    .size(22.dp),
                            )
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Text(
                                    text = opt.label,
                                    style = MaterialTheme.typography.bodyLarge,
                                    color = MaterialTheme.colorScheme.onSurface,
                                    fontWeight = if (chosen) FontWeight.SemiBold else FontWeight.Normal,
                                )
                                if (question.recommended == opt.id) {
                                    Text(
                                        text = "Recommended: ${question.reason.orEmpty()}",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                }
                                if (!opt.preview.isNullOrBlank()) {
                                    Text(
                                        text = opt.preview,
                                        style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                }
                            }
                        }
                    }
                }
            }

            if (question.problem.isNotBlank()) {
                Text(
                    text = question.problem,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.error,
                    modifier = Modifier.padding(horizontal = 8.dp),
                )
            }
        }
    }
}
