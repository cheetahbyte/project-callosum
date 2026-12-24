package com.github.cheetahbyte.project_callosum.apps.android.native_

import android.graphics.Bitmap
import android.os.SystemClock
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.size
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.nio.ByteBuffer

private object BotMascotNative {
    val loaded: Boolean = runCatching {
        System.loadLibrary("callosum_mascot")
        nativeAvailable()
    }.getOrDefault(false)

    external fun nativeAvailable(): Boolean
    external fun nativeNew(optionsJson: ByteArray): Long
    external fun nativeRender(handle: Long, frameJson: ByteArray, outPixels: ByteArray): Boolean
    external fun nativeClose(handle: Long)
}

private class MascotSession {
    private var handle: Long = 0L
    private var madeKey: String = ""
    private val startNanos: Long = SystemClock.elapsedRealtimeNanos()
    private var working: Boolean = false
    private var changedNanos: Long = startNanos
    private var pixelBuffer: ByteArray = ByteArray(0)

    @Synchronized
    fun render(options: String, size: Int, isWorking: Boolean, still: Boolean): ImageBitmap? {
        if (!BotMascotNative.loaded || size <= 0) return null
        val key = "$options|$size"
        if (madeKey != key) {
            val fields = runCatching { JSONObject(options) }.getOrNull() ?: return null
            fields.put("size", size)
            if (handle != 0L) {
                BotMascotNative.nativeClose(handle)
                handle = 0L
            }
            handle = BotMascotNative.nativeNew(fields.toString().toByteArray(Charsets.UTF_8))
            madeKey = key
        }
        if (handle == 0L) return null

        val now = SystemClock.elapsedRealtimeNanos()
        if (working != isWorking) {
            working = isWorking
            changedNanos = now
        }
        val frame = JSONObject().apply {
            put("state", if (isWorking) "working" else "idle")
            put("mood", "neutral")
            put("time", (now - startNanos) / 1_000_000_000.0)
            put("state_age", (now - changedNanos) / 1_000_000_000.0)
            put("reduced_motion", still)
        }
        val expectedBytes = size * size * 4
        if (pixelBuffer.size != expectedBytes) {
            pixelBuffer = ByteArray(expectedBytes)
        }
        val ok = BotMascotNative.nativeRender(
            handle,
            frame.toString().toByteArray(Charsets.UTF_8),
            pixelBuffer,
        )
        if (!ok) return null
        val bitmap = Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888)
        bitmap.copyPixelsFromBuffer(ByteBuffer.wrap(pixelBuffer))
        return bitmap.asImageBitmap()
    }

    @Synchronized
    fun close() {
        if (handle != 0L) {
            BotMascotNative.nativeClose(handle)
            handle = 0L
        }
        madeKey = ""
    }
}

@Composable
fun MascotView(
    look: Look?,
    state: ChatState = ChatState.IDLE,
    animated: Boolean = true,
    size: Dp,
    modifier: Modifier = Modifier,
) {
    val density = LocalDensity.current
    val pixels = remember(size, density) {
        with(density) { size.roundToPx().coerceIn(32, 384) }
    }
    val session = remember { MascotSession() }
    var image by remember { mutableStateOf<ImageBitmap?>(null) }
    val fallbackColor = look?.bubble?.let(::parseHexColor) ?: MaterialTheme.colorScheme.primary

    DisposableEffect(session) {
        onDispose { session.close() }
    }

    val options = look?.mascot
    val working = state == ChatState.WORKING
    val still = !animated

    LaunchedEffect(options, pixels, working, still) {
        if (options.isNullOrBlank() || !BotMascotNative.loaded) {
            image = null
            return@LaunchedEffect
        }
        val periodMs = if (working) 42L else 66L
        while (isActive) {
            val started = SystemClock.elapsedRealtime()
            val frame = withContext(Dispatchers.Default) {
                session.render(options, pixels, working, still)
            }
            if (frame != null) {
                image = frame
            } else {
                return@LaunchedEffect
            }
            if (still) return@LaunchedEffect
            val elapsed = SystemClock.elapsedRealtime() - started
            val wait = (periodMs - elapsed).coerceAtLeast(8L)
            delay(wait)
        }
    }

    Box(
        modifier = modifier.size(size),
        contentAlignment = Alignment.Center,
    ) {
        val current = image
        if (current != null) {
            Image(
                bitmap = current,
                contentDescription = null,
                contentScale = ContentScale.Fit,
                modifier = Modifier.fillMaxSize(),
            )
        } else if (look != null && !BotMascotNative.loaded) {
            Canvas(modifier = Modifier.fillMaxSize()) {
                drawCircle(
                    color = fallbackColor,
                    radius = this.size.minDimension * 0.36f,
                )
            }
        }
    }
}
