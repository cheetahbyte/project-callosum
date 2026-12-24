package com.github.cheetahbyte.project_callosum.apps.android.native_

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.Settings
import android.widget.FrameLayout
import androidx.core.content.FileProvider
import java.io.File
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.LoadingIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.ComposeView
import androidx.compose.ui.platform.ViewCompositionStrategy
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.LifecycleOwner
import dev.mygo.Native

class CallosumUpdateFileProvider : FileProvider()

fun makeScreen(): Screen = CallosumScreenView(Native.activity ?: Native.context)

private class CallosumScreenView(context: Context) : FrameLayout(context), Screen {
    private val store = CallosumStore()
    private val lifecycleObserver = LifecycleEventObserver { _, event ->
        when (event) {
            Lifecycle.Event.ON_RESUME -> store.act("foreground")
            Lifecycle.Event.ON_PAUSE -> store.act("background")
            else -> Unit
        }
    }

    init {
        val compose = ComposeView(context).apply {
            layoutParams = LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT)
            setViewCompositionStrategy(ViewCompositionStrategy.DisposeOnDetachedFromWindow)
            setContent {
                CallosumExpressiveTheme {
                    CallosumRoot(store = store)
                }
            }
        }
        addView(compose)
    }

    override fun onAttachedToWindow() {
        super.onAttachedToWindow()
        (Native.activity as? LifecycleOwner)?.lifecycle?.addObserver(lifecycleObserver)
        store.onAttached()
    }

    override fun onDetachedFromWindow() {
        (Native.activity as? LifecycleOwner)?.lifecycle?.removeObserver(lifecycleObserver)
        super.onDetachedFromWindow()
    }

    override fun setState(stateJSON: String) {
        store.take(stateJSON)
    }

    override fun onAction(fn: (String) -> Unit) {
        store.setActionListener(fn)
    }

    override fun cacheDir(): String {
        val dir = File(context.cacheDir, "updates")
        dir.mkdirs()
        return dir.absolutePath
    }

    override fun installAPK(path: String) {
        val appContext = context.applicationContext
        val file = File(path)
        if (!file.exists()) {
            throw IllegalStateException("Update file not found.")
        }
        if (!appContext.packageManager.canRequestPackageInstalls()) {
            val settingsIntent = Intent(
                Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                Uri.parse("package:${appContext.packageName}"),
            ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            appContext.startActivity(settingsIntent)
            throw IllegalStateException("Allow “Install unknown apps” for Callosum, then tap Install again.")
        }
        val uri = FileProvider.getUriForFile(
            appContext,
            "${appContext.packageName}.updates.fileprovider",
            file,
        )
        val installIntent = Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(uri, "application/vnd.android.package-archive")
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        appContext.startActivity(installIntent)
    }
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
private fun CallosumRoot(store: CallosumStore) {
    val state = store.state
    when {
        state.phase == Phase.UNPAIRED -> PairScreen(store = store)
        state.phase == Phase.CONNECTING && state.chats.isEmpty() && state.host.isEmpty() -> {
            Surface(
                color = MaterialTheme.colorScheme.surface,
                modifier = Modifier.fillMaxSize(),
            ) {
                Box(contentAlignment = Alignment.Center, modifier = Modifier.fillMaxSize()) {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(16.dp),
                    ) {
                        LoadingIndicator()
                        Text(
                            text = "Connecting",
                            style = MaterialTheme.typography.titleMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }
        }
        else -> {
            val activeChat = store.path.lastOrNull()
            AnimatedContent(
                targetState = activeChat,
                transitionSpec = {
                    if (targetState != null) {
                        (slideInHorizontally { it / 3 } + fadeIn()) togetherWith (slideOutHorizontally { -it / 4 } + fadeOut())
                    } else {
                        (slideInHorizontally { -it / 4 } + fadeIn()) togetherWith (slideOutHorizontally { it / 3 } + fadeOut())
                    }
                },
                label = "rootNav",
            ) { chatId ->
                if (chatId == null) {
                    HomeScreen(store = store)
                } else {
                    ChatScreen(store = store, chatId = chatId)
                }
            }
        }
    }
}
