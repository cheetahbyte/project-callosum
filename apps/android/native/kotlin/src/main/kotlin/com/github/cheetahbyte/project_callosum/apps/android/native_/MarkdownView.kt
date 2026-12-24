package com.github.cheetahbyte.project_callosum.apps.android.native_

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp

private sealed interface MarkdownBlock {
    data class Prose(val text: String) : MarkdownBlock
    data class Heading(val text: String) : MarkdownBlock
    data class Code(val text: String) : MarkdownBlock
    data class Item(val marker: String, val depth: Int, val text: String) : MarkdownBlock
}

private val headingRegex = Regex("""^#{1,6}\s+(.*)$""")
private val itemRegex = Regex("""^(\s*)([-*+]|\d+[.)])\s+(.*)$""")

@Composable
fun MarkdownView(
    text: String,
    modifier: Modifier = Modifier,
) {
    val blocks = remember(text) { parseMarkdownBlocks(text) }
    val codeBg = MaterialTheme.colorScheme.surfaceContainerHighest
    val inlineCodeBg = MaterialTheme.colorScheme.surfaceContainerHighest.copy(alpha = 0.85f)
    val contentColor = LocalContentColor.current
    val linkColor = MaterialTheme.colorScheme.primary

    SelectionContainer {
        Column(
            modifier = modifier,
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            for (block in blocks) {
                when (block) {
                    is MarkdownBlock.Prose -> {
                        Text(
                            text = parseInlineMarkdown(block.text, inlineCodeBg, linkColor),
                            style = MaterialTheme.typography.bodyLarge,
                            color = contentColor,
                        )
                    }
                    is MarkdownBlock.Heading -> {
                        Text(
                            text = parseInlineMarkdown(block.text, inlineCodeBg, linkColor),
                            style = MaterialTheme.typography.titleMedium,
                            color = contentColor,
                            modifier = Modifier.padding(top = 4.dp),
                        )
                    }
                    is MarkdownBlock.Code -> {
                        Surface(
                            color = codeBg,
                            shape = RoundedCornerShape(14.dp),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(
                                text = block.text,
                                style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                                color = MaterialTheme.colorScheme.onSurface,
                                modifier = Modifier
                                    .horizontalScroll(rememberScrollState())
                                    .padding(12.dp),
                            )
                        }
                    }
                    is MarkdownBlock.Item -> {
                        Row(
                            modifier = Modifier.padding(start = (block.depth * 16).dp),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                text = block.marker,
                                style = MaterialTheme.typography.bodyLarge,
                                color = contentColor.copy(alpha = 0.65f),
                            )
                            Text(
                                text = parseInlineMarkdown(block.text, inlineCodeBg, linkColor),
                                style = MaterialTheme.typography.bodyLarge,
                                color = contentColor,
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                }
            }
        }
    }
}

private fun parseMarkdownBlocks(text: String): List<MarkdownBlock> {
    val out = mutableListOf<MarkdownBlock>()
    val lines = mutableListOf<String>()
    var inCode = false

    fun flush() {
        val joined = lines.joinToString("\n")
        if (inCode) {
            out += MarkdownBlock.Code(joined)
        } else if (joined.isNotEmpty()) {
            out += MarkdownBlock.Prose(joined)
        }
        lines.clear()
    }

    for (line in text.split("\n")) {
        val trimmed = line.trim()
        when {
            trimmed.startsWith("```") -> {
                flush()
                inCode = !inCode
            }
            inCode -> lines += line
            trimmed.isEmpty() -> flush()
            headingRegex.matches(trimmed) -> {
                flush()
                val match = headingRegex.matchEntire(trimmed)!!
                out += MarkdownBlock.Heading(match.groupValues[1])
            }
            itemRegex.matches(line) -> {
                flush()
                val match = itemRegex.matchEntire(line)!!
                val indent = match.groupValues[1].length / 2
                val rawMarker = match.groupValues[2]
                val marker = if (rawMarker in listOf("-", "*", "+")) "•" else rawMarker
                out += MarkdownBlock.Item(marker = marker, depth = indent, text = match.groupValues[3])
            }
            else -> lines += line
        }
    }
    if (!inCode || lines.isNotEmpty()) flush()
    return out
}

private fun parseInlineMarkdown(text: String, codeBg: Color, linkColor: Color): AnnotatedString = buildAnnotatedString {
    var i = 0
    val n = text.length
    while (i < n) {
        when {
            text.startsWith("**", i) -> {
                val end = text.indexOf("**", i + 2)
                if (end > i + 2) {
                    pushStyle(SpanStyle(fontWeight = FontWeight.SemiBold))
                    append(text.substring(i + 2, end))
                    pop()
                    i = end + 2
                } else {
                    append(text[i])
                    i++
                }
            }
            text[i] == '`' -> {
                val end = text.indexOf('`', i + 1)
                if (end > i + 1) {
                    pushStyle(SpanStyle(fontFamily = FontFamily.Monospace, background = codeBg))
                    append(text.substring(i + 1, end))
                    pop()
                    i = end + 1
                } else {
                    append(text[i])
                    i++
                }
            }
            text[i] == '*' || text[i] == '_' -> {
                val marker = text[i]
                val end = text.indexOf(marker, i + 1)
                if (end > i + 1 && !text[i + 1].isWhitespace()) {
                    pushStyle(SpanStyle(fontStyle = FontStyle.Italic))
                    append(text.substring(i + 1, end))
                    pop()
                    i = end + 1
                } else {
                    append(text[i])
                    i++
                }
            }
            text[i] == '[' -> {
                val closeBracket = text.indexOf(']', i + 1)
                if (closeBracket > i + 1 && closeBracket + 1 < n && text[closeBracket + 1] == '(') {
                    val closeParen = text.indexOf(')', closeBracket + 2)
                    if (closeParen > closeBracket + 2) {
                        pushStyle(SpanStyle(color = linkColor, fontWeight = FontWeight.Medium))
                        append(text.substring(i + 1, closeBracket))
                        pop()
                        i = closeParen + 1
                    } else {
                        append(text[i])
                        i++
                    }
                } else {
                    append(text[i])
                    i++
                }
            }
            else -> {
                append(text[i])
                i++
            }
        }
    }
}
