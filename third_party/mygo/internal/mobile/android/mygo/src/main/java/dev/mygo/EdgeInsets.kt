package dev.mygo

import android.graphics.Color
import android.os.Build
import android.view.View
import android.view.Window
import android.view.WindowManager
import androidx.core.graphics.Insets
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsAnimationCompat
import androidx.core.view.WindowInsetsCompat

@Suppress("DEPRECATION")
internal fun Window.edgeToEdge(darkIcons: Boolean) {
    WindowCompat.setDecorFitsSystemWindows(this, false)
    statusBarColor = Color.TRANSPARENT
    navigationBarColor = Color.TRANSPARENT
    if (Build.VERSION.SDK_INT >= 29) {
        isStatusBarContrastEnforced = false
        isNavigationBarContrastEnforced = false
    }
    if (Build.VERSION.SDK_INT >= 30) attributes = attributes.apply {
        layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_ALWAYS
    }
    WindowCompat.getInsetsController(this, decorView).apply {
        isAppearanceLightStatusBars = darkIcons
        isAppearanceLightNavigationBars = darkIcons
    }
}

// onApply receives the end state before the first animation frame. Hold
// the previous IME extent until onProgress to avoid jumping twice.
internal fun View.observeInsets(owner: () -> HostWindow?, apply: (Insets, Insets, Insets) -> Unit) {
    val type = WindowInsetsCompat.Type.ime()
    val running = mutableSetOf<WindowInsetsAnimationCompat>()
    var previous = Insets.NONE
    var target: WindowInsetsCompat? = null
    fun dispatch(i: WindowInsetsCompat, frame: Boolean) {
        val safe = i.getInsets(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout())
        val bars = Insets.max(safe, i.displayCutout?.waterfallInsets ?: Insets.NONE)
        val ime = if (frame || running.isEmpty()) i.getInsets(type) else previous
        if (previous.bottom > 0 && ime.bottom == 0) owner()?.let { Go.send(Event.textInputEnded(it.id)) }
        previous = ime
        apply(bars, ime, i.getInsets(WindowInsetsCompat.Type.tappableElement()))
    }
    ViewCompat.setOnApplyWindowInsetsListener(this) { _, i ->
        target = i
        dispatch(i, false)
        i
    }
    ViewCompat.setWindowInsetsAnimationCallback(this, object : WindowInsetsAnimationCompat.Callback(DISPATCH_MODE_CONTINUE_ON_SUBTREE) {
        override fun onPrepare(animation: WindowInsetsAnimationCompat) {
            if (animation.typeMask and type != 0) running.add(animation)
        }
        override fun onProgress(i: WindowInsetsCompat, animations: MutableList<WindowInsetsAnimationCompat>): WindowInsetsCompat {
            if (running.isNotEmpty()) dispatch(i, true)
            return i
        }
        override fun onEnd(animation: WindowInsetsAnimationCompat) {
            if (running.remove(animation) && running.isEmpty()) target?.let { dispatch(it, false) }
        }
    })
}
