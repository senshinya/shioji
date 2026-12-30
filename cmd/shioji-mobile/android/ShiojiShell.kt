package dev.mygo

import android.animation.Animator
import android.animation.AnimatorListenerAdapter
import android.animation.ValueAnimator
import android.app.Activity
import android.app.Dialog
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.graphics.*
import android.graphics.drawable.BitmapDrawable
import android.graphics.drawable.Drawable
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Build
import android.provider.Settings
import android.util.Base64
import android.view.*
import android.view.animation.PathInterpolator
import android.view.ViewGroup.LayoutParams.MATCH_PARENT as FILL
import android.view.ViewGroup.LayoutParams.WRAP_CONTENT as WRAP
import android.view.inputmethod.InputMethodManager
import android.view.inputmethod.EditorInfo
import android.widget.*
import androidx.browser.customtabs.CustomTabsIntent
import androidx.core.graphics.ColorUtils
import androidx.core.widget.doAfterTextChanged
import androidx.window.layout.FoldingFeature
import androidx.window.layout.WindowInfoTracker
import androidx.window.layout.WindowMetricsCalculator
import com.google.android.material.dialog.MaterialAlertDialogBuilder
import kotlinx.coroutines.*
import org.json.JSONArray
import org.json.JSONObject
import kotlin.math.roundToInt

internal fun emit(name: String, value: Any? = null) = PluginHost.emit("shiojiUIKit", name, value)
internal fun window(id: Long) = HostImpl.windows[id]
internal val activity get() = PluginHost.activity ?: throw PluginFailure("Unavailable","窗口不可用")
internal val canvasColor get() = if (activity.resources.configuration.uiMode and 48 == 32) 0xff111113.toInt() else Color.WHITE
internal val lightCanvas get() = ColorUtils.calculateLuminance(canvasColor) > .45
internal fun Dialog.present() {
    show()
    window?.edgeToEdge(lightCanvas)
}
internal fun JSONArray.objects() = (0 until length()).map { getJSONObject(it) }

class ShiojiShell : MyGoPlugin {
    private val root get() = HostImpl.root
    private lateinit var tabs: Navigation.Tabs
    private lateinit var detail: Navigation.Stack
    private lateinit var nav: TabStrip
    private lateinit var home: JSONObject
    private val headers = mutableMapOf<Long, JSONObject>()
    private val terminals = mutableSetOf<Long>()
    private val files = ShiojiFileBridge()
    private val menus = ShiojiContextMenus()
    private val forms = mutableMapOf<Long,Dialog>()
    private val network by lazy { ShiojiTailnetNetwork().apply { start() } }
    private var hinge: Rect? = null
    private var foldingJob: Job? = null
    private var width = 0
    private var landscapePad = false
    private var density = 0f
    private var sidebar = true
    private var sidebarProgress = 1f
    private var sidebarAnimation: ValueAnimator? = null
    private var drawer = false
    private var drawerProgress = 0f
    private var drawerAnimation: ValueAnimator? = null
    private var startX = 0f
    private var startY = 0f
    private var tracking = false
    private lateinit var shade: View
    private var search: EditText? = null
    private var searchAnim: ValueAnimator? = null
    private var navBarVisible = true
    private var navBarAnim: ValueAnimator? = null
    private var pageSlide: ValueAnimator? = null
    private var reduced = false
        set(value) { field = value; Navigation.reduceMotion = value }
    private var portraitRail = false
    private val wide get() = width >= 840 && !portraitRail
    private val medium get() = width in 600..839 || portraitRail
    private val resize = Runnable { resizeNow() }

    private fun watchFolding() {
        foldingJob?.cancel()
        val a = activity
        foldingJob = CoroutineScope(Dispatchers.Main).launch {
            WindowInfoTracker.getOrCreate(a).windowLayoutInfo(a).collect { info ->
                hinge = info.displayFeatures.filterIsInstance<FoldingFeature>().firstOrNull {
                    it.isSeparating && it.orientation == FoldingFeature.Orientation.VERTICAL
                }?.bounds
                scheduleLayout()
            }
        }
    }

    private fun scheduleLayout() {
        root.removeCallbacks(resize)
        root.postDelayed(resize,120)
    }

    private fun configure(args: JSONObject) {
        ShiojiAppUpdate.cleanOnLaunch()
        home = args
        menus.icons = args.optJSONObject("icons") ?: JSONObject()
        reduced = args.optBoolean("reduceMotion")
        tabs = Navigation.tabs.values.first()
        tabs.bar.visibility = View.GONE
        detail = Navigation.mount(requireNotNull(window(args.getLong("detail"))))
        Navigation.secondary = detail
        tabs.content.addView(detail)
        // The surface retains its full width. Moving its parent changes
        // the covered right edge even when the surface itself did not resize.
        detail.addOnLayoutChangeListener { _,l,_,_,_,oldL,_,_,_ ->
            if (l != oldL) detail.pages.forEach { it.window.reportSize() }
        }
        val ctx = tabs.context
        shade = View(ctx).apply {
            setBackgroundColor(0x44000000)
            setOnClickListener { setDrawer(false) }
            elevation = dp(2).toFloat()
            visibility = View.GONE
        }
        tabs.stacks.first().addView(shade,FrameLayout.LayoutParams(FILL,FILL))
        Navigation.dismissOverlay = { if (drawer) { setDrawer(false); true } else false }
        Navigation.interceptTabs = ::intercept
        nav = TabStrip(ctx)
        tabs.addView(nav)
        Navigation.onConfiguration = ::scheduleLayout
        val sessions = tabs.stacks.first()
        var top = sessions.pages.last()
        Navigation.layoutTabs = {
            // A toolbar pop removes the editor without first blurring its SurfaceView.
            val next = sessions.pages.last()
            if (next !== top && (sessions.pages.size == 1 || portraitRail && top !in sessions.pages)) {
                // Commit the IME's marked word while the outgoing draft is still mounted.
                finishEditing(top)
            }
            top = next
            arrange()
        }
        Navigation.onInsets = { if (width > 0) arrange() }
        Navigation.stylePage = ::style
        Navigation.onKey = ::key
        Navigation.onForget = { id -> headers.remove(id); terminals.remove(id); menus.forget(id); forms[id]?.dismiss() }
        tabs.stacks.forEach { it.pages.forEach(::style) }
        root.addOnLayoutChangeListener { _,l,t,r,b,ol,ot,or,ob ->
            if (r-l != or-ol || b-t != ob-ot) scheduleLayout()
        }
        root.addOnAttachStateChangeListener(object : View.OnAttachStateChangeListener {
            override fun onViewAttachedToWindow(v: View) { watchFolding(); scheduleLayout() }
            override fun onViewDetachedFromWindow(v: View) {
                foldingJob?.cancel()
                root.removeCallbacks(resize)
                settleSidebar()
            }
        })
        watchFolding()
        emit("prominentCompose", true)
        resizeNow()
    }

    private fun resizeNow() {
        if (PluginHost.activity == null) return
        val bounds = WindowMetricsCalculator.getOrCreate().computeCurrentWindowMetrics(activity).bounds
        val w = (bounds.width()/HostImpl.density + .5f).toInt()
        val rail = w >= 600 && bounds.height() >= bounds.width() && hinge == null
        val changed = width == 0 || wide != (w >= 840 && !rail)
        val rebuild = width == 0 || portraitRail != rail || medium != (w in 600..839 || rail) || density != HostImpl.density
        if (portraitRail != rail) {
            portraitRail = rail
            emit("portraitRail",rail)
            if (rail) forms[tabs.stacks[2].pages.first().window.id]?.dismiss()
        }
        density = HostImpl.density
        width = w
        // Window metrics include the areas covered by the IME and system bars.
        landscapePad = wide && activity.resources.configuration.smallestScreenWidthDp >= 600 &&
            bounds.width() > bounds.height()
        emit("windowClass",w)
        if (changed) {
            sidebar = true
            settleSidebar()
            if (wide) tabs.select(0)
            emit("wideChanged",wide)
        }
        if (rebuild) buildNavigation()
        arrange()
        reportSplit()
    }

    private fun reportSplit() {
        emit("splitMetrics",mapOf("width" to width,"landscape" to landscapePad,"sidebarVisible" to (wide && sidebar)))
    }

    private fun settleSidebar() {
        val animation = sidebarAnimation
        sidebarAnimation = null
        animation?.cancel()
        sidebarProgress = if (sidebar) 1f else 0f
    }

    private fun showSidebar(show: Boolean) {
        if (!wide || sidebar == show) return
        sidebar = show
        val start = sidebarProgress
        settleSidebar()
        val end = sidebarProgress
        if (!reduced && ValueAnimator.areAnimatorsEnabled() && tabs.selected == 0 &&
            tabs.isLaidOut && start != end) {
            // Retarget from the displayed position, including a mid-swipe reversal.
            sidebarProgress = start
            val motion = ValueAnimator.ofFloat(start, end)
            sidebarAnimation = motion
            motion.duration = (260 * kotlin.math.abs(end-start)).toLong().coerceAtLeast(90)
            motion.interpolator = PathInterpolator(.22f, .61f, .36f, 1f)
            motion.addUpdateListener {
                sidebarProgress = it.animatedValue as Float
                layoutSplit()
            }
            motion.addListener(object : AnimatorListenerAdapter() {
                override fun onAnimationEnd(animation: Animator) {
                    if (sidebarAnimation !== animation) return
                    sidebarAnimation = null
                    layoutSplit()
                }
            })
            motion.start()
        }
        layoutSplit()
        reportSplit()
    }

    private fun canDrawList() = medium && !portraitRail && tabs.selected == 0 && tabs.stacks[0].pages.size > 1 && hinge == null

    private fun settleDrawer() {
        val animation = drawerAnimation
        drawerAnimation = null
        animation?.cancel()
        drawerProgress = if (drawer) 1f else 0f
    }

    private fun setDrawer(open: Boolean) {
        if (open == drawer || open && !canDrawList()) return
        drawer = open
        val target = if (open) 1f else 0f
        val distance = kotlin.math.abs(target - drawerProgress)
        if (reduced || !ValueAnimator.areAnimatorsEnabled() || distance == 0f || !canDrawList()) {
            settleDrawer()
            arrange()
            return
        }
        val previous = drawerAnimation
        val motion = ValueAnimator.ofFloat(drawerProgress, target)
        drawerAnimation = motion
        previous?.cancel()
        motion.duration = (200 * distance).roundToInt().coerceAtLeast(1).toLong()
        motion.addUpdateListener {
            drawerProgress = it.animatedValue as Float
            positionDrawer()
        }
        motion.addListener(object : AnimatorListenerAdapter() {
            override fun onAnimationEnd(animation: Animator) {
                if (drawerAnimation !== animation) return
                drawerAnimation = null
                layoutSplit()
            }
        })
        arrange()
        motion.start()
    }

    private fun positionDrawer() {
        tabs.stacks.first().pages.first().view.translationX = dp(304) * (drawerProgress - 1f)
        shade.alpha = drawerProgress
    }

    // Limit horizontal swipes to the rail, drawer or sidebar separator.
    // Leave Android's back edge and the Diff scrolling surface alone.
    private fun intercept(e: MotionEvent): Boolean {
        val x = e.x - tabs.paddingLeft
        when (e.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                startX = x
                startY = e.y
                tracking = tabs.selected == 0 && x > dp(24) && when {
                    canDrawList() -> x < dp(if (drawer) 376 else 72)
                    wide && sidebar -> kotlin.math.abs(x-tabs.stacks[0].width) < dp(18)
                    wide -> x < dp(48)
                    else -> false
                }
            }
            MotionEvent.ACTION_MOVE -> if (tracking) {
                val dx = x-startX
                if (e.pointerCount != 1 || kotlin.math.abs(e.y-startY) > dp(20)) tracking = false
                else if (kotlin.math.abs(dx) > dp(32)) {
                    tracking = false
                    if (wide) showSidebar(dx > 0) else setDrawer(dx > 0)
                    return true
                }
            }
            else -> tracking = false
        }
        return false
    }

    private class Destination(
        context: Context, title: CharSequence?, image: Drawable?, private val rail: Boolean, val fixedLabel: Boolean
    ) : FrameLayout(context) {
        private val icon = ImageView(context)
        private val label = TextView(context)
        val iconSlot = dp(48)
        val captionSize get() = label.measuredHeight + dp(if (rail) 3 else 1)
        var weight = 0f
            set(value) {
                if (field == value) return
                field = value
                when {
                    !rail -> alpha = .70f + .30f * weight
                    fixedLabel -> alpha = .58f + .42f * weight
                    else -> requestLayout()
                }
            }

        init {
            contentDescription = title
            icon.setImageDrawable(image?.mutate())
            val side = dp(if (rail) 21 else 24)
            addView(icon, LayoutParams(side, side, Gravity.CENTER))
            label.text = title
            label.importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
            label.isSingleLine = true
            label.includeFontPadding = false
            label.textSize = 12f
            if (!rail) {
                label.typeface = Typeface.create(Typeface.DEFAULT, 600, false)
                label.setAutoSizeTextTypeUniformWithConfiguration(10, 12, 1, android.util.TypedValue.COMPLEX_UNIT_SP)
            }
            addView(label, LayoutParams(WRAP, WRAP, Gravity.CENTER))
        }

        override fun onMeasure(widthSpec: Int, heightSpec: Int) {
            super.onMeasure(widthSpec, heightSpec)
            if (rail) {
                val extent = if (fixedLabel) dp(68) else iconSlot + (captionSize * weight).roundToInt()
                setMeasuredDimension(measuredWidth, extent)
            }
        }

        override fun onLayout(changed: Boolean, l: Int, t: Int, r: Int, b: Int) {
            super.onLayout(changed, l, t, r, b)
            val stacked = !rail || fixedLabel
            val shift = -captionSize * (if (stacked) 1f else weight) / 2f
            icon.translationY = shift
            label.translationY = shift + (icon.height + label.height) / 2f + dp(if (rail) 3 else 1)
            label.alpha = if (stacked) 1f else (weight * 2f - 1f).coerceAtLeast(0f)
            alpha = if (rail) .58f + .42f * weight else .70f + .30f * weight
        }

        fun style(active: Boolean, ink: Int) {
            isSelected = active
            label.setTextColor(ink)
            icon.setColorFilter(ink)
        }
    }

    private inner class TabStrip(context: Context) : LinearLayout(context) {
        // The full-height session SurfaceView and the pages with a native
        // toolbar leave different holes in the window. While they move,
        // let the compositor use actual alpha instead of a stationary hole.
        override fun gatherTransparentRegion(region: Region?): Boolean {
            val result = super.gatherTransparentRegion(region)
            if (pageSlide != null) region?.setEmpty()
            return result
        }

        private val fill = Paint(Paint.ANTI_ALIAS_FLAG)
        private val glass = Paint(Paint.ANTI_ALIAS_FLAG)
        private val rim = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.STROKE }
        private val surfaces = arrayOf(glass, rim)
        private var tint: Int? = null

        // Match the two surfaces of GlassTabDock over the solid navigation
        // background. The system navigation inset stays outside both capsules.
        private fun styleDock(ink: Int) {
            if (tint == ink) return
            tint = ink
            val stops = if (lightCanvas) {
                intArrayOf(Color.WHITE, 0xfff7f7f8.toInt(), 0xfffbfbfc.toInt())
            } else {
                intArrayOf(0xff303034.toInt(), 0xff212124.toInt(), 0xff27272a.toInt())
            }
            glass.shader = LinearGradient(0f, paddingTop.toFloat(), 0f, (paddingTop + dp(62)).toFloat(),
                stops, null, Shader.TileMode.CLAMP)
            glass.setShadowLayer(dp(6).toFloat(), 0f, dp(2).toFloat(), if (lightCanvas) 0x13000000 else 0x48000000)
            rim.color = ColorUtils.setAlphaComponent(ink, if (lightCanvas) 38 else 45)
            rim.strokeWidth = HostImpl.density * .6f
        }

        private fun drawCapsule(canvas: Canvas, left: Int, right: Int, button: View) {
            val r = button.height / 2f
            for (paint in surfaces) {
                canvas.drawRoundRect(left.toFloat(), button.top.toFloat(), right.toFloat(), button.bottom.toFloat(), r, r, paint)
            }
        }

        private var selected = -1
        private var position = 0f
        private var motion: ValueAnimator? = null
        private val buttons get() = ((if (orientation == VERTICAL) 1 else 0) until childCount).mapNotNull { getChildAt(it) as? Destination }

        fun reset() {
            motion?.cancel()
            selected = -1
            tint = null
            removeAllViews()
        }

        fun select(index: Int, ink: Int, animated: Boolean) {
            if (orientation == HORIZONTAL) styleDock(ink)
            fill.color = ColorUtils.setAlphaComponent(ink, if (orientation == HORIZONTAL) 20 else 22)
            val items = buttons
            items.forEachIndexed { i, item -> item.style(index == i, ink) }
            val move = animated && isLaidOut && isShown && selected >= 0 && ValueAnimator.areAnimatorsEnabled()
            if (index == selected && move) return
            motion?.cancel()
            selected = index
            val start = position
            val weights = items.map { it.weight }
            fun place(progress: Float) {
                position = start + (index - start) * progress
                items.forEachIndexed { i, item ->
                    val end = if (index == i) 1f else 0f
                    item.weight = weights[i] + (end - weights[i]) * progress
                }
                invalidate()
            }
            if (!move) return place(1f)
            motion = ValueAnimator.ofFloat(0f, 1f).apply {
                duration = 260
                interpolator = PathInterpolator(.22f, .61f, .36f, 1f)
                addUpdateListener { place(it.animatedValue as Float) }
                start()
            }
        }

        override fun dispatchDraw(canvas: Canvas) {
            val first = getChildAt(if (orientation == VERTICAL) 1 else 0)
            if (selected >= 0 && first is Destination) {
                val rail = orientation == VERTICAL
                if (!rail) {
                    val compose = getChildAt(childCount - 1)
                    drawCapsule(canvas, first.left - dp(4), compose.left - dp(8), first)
                    drawCapsule(canvas, compose.left, compose.right, compose)
                    // All three phone destinations keep equal widths as selection moves.
                    val x = first.left + first.width * (position + .5f)
                    val r = first.height / 2f - dp(4)
                    val halfWidth = first.width / 2f
                    canvas.drawRoundRect(x - halfWidth, first.top + dp(4).toFloat(),
                        x + halfWidth, first.bottom - dp(4).toFloat(), r, r, fill)
                } else {
                    val extent = if (first.fixedLabel) first.height else first.iconSlot + first.captionSize
                    val offset = (if (first.fixedLabel) extent else first.iconSlot) * position + extent / 2f
                    val x = first.left + first.width / 2f
                    val y = first.top + offset
                    val rx = if (first.fixedLabel) dp(30).toFloat() else first.width / 2f - dp(3)
                    val ry = extent / 2f - dp(4)
                    val radius = if (first.fixedLabel) dp(16).toFloat() else ry
                    canvas.drawRoundRect(x-rx, y-ry, x+rx, y+ry, radius, radius, fill)
                }
            }
            super.dispatchDraw(canvas)
        }
    }

    private fun buildNavigation() {
        nav.reset()
        tabs.orientation = if (medium) LinearLayout.HORIZONTAL else LinearLayout.VERTICAL
        nav.orientation = if (medium) LinearLayout.VERTICAL else LinearLayout.HORIZONTAL
        tabs.removeView(nav)
        tabs.addView(nav,if (medium) 0 else tabs.childCount,if (medium) LinearLayout.LayoutParams(dp(72),FILL) else LinearLayout.LayoutParams(FILL,WRAP))
        tabs.content.layoutParams = if (medium) LinearLayout.LayoutParams(0,FILL,1f) else LinearLayout.LayoutParams(FILL,0,1f)
        nav.gravity = if (medium) Gravity.TOP or Gravity.CENTER_HORIZONTAL else Gravity.CENTER
        val bytes = Base64.decode(home.getString("composeIcon"), Base64.DEFAULT)
        val image = BitmapFactory.decodeByteArray(bytes, 0, bytes.size)
        val plus = if (portraitRail) {
            Destination(nav.context, "新建", BitmapDrawable(nav.resources, image), rail = true, fixedLabel = true).apply {
                weight = 1f
            }
        } else ImageButton(nav.context).apply {
            setImageBitmap(image)
            scaleType = ImageView.ScaleType.FIT_CENTER
            val inset = dp(if (medium) 12 else 19)
            setPadding(inset, inset, inset, inset)
            if (!medium) background = null
        }
        plus.contentDescription = "新建会话"
        plus.setOnClickListener {
            setDrawer(false)
            pageSlide?.end()
            if (portraitRail) selectRailTab(0, compose = true) else tabs.select(0)
            emit("compose")
        }
        if (portraitRail) nav.addView(plus, LinearLayout.LayoutParams(FILL, WRAP))
        else if (medium) nav.addView(plus, LinearLayout.LayoutParams(dp(48), dp(48)).apply {
            setMargins(dp(10), dp(5), dp(10), dp(5))
        })
        tabs.stacks.indices.forEach { i ->
            val item = tabs.bar.menu.getItem(i)
            val button = Destination(nav.context, item.title, item.icon, medium, portraitRail).apply {
                setOnClickListener {
                    if (portraitRail) selectRailTab(i)
                    else if (i == 0 && canDrawList()) setDrawer(!drawer)
                    else if (medium && i == 2) showSettings()
                    else {
                        if (tabs.selected == i || i == 1) Navigation.reveal(tabs.stacks[i].pages.first().window)
                        selectDestination(i)
                        Go.send(Event.tabSelected(tabs.id,i.toLong()))
                    }
                }
            }
            nav.addView(button, if (medium) LinearLayout.LayoutParams(FILL, WRAP) else LinearLayout.LayoutParams(0, dp(62), 1f))
        }
        if (!medium) nav.addView(plus, LinearLayout.LayoutParams(dp(62),dp(62)).apply { leftMargin = dp(12) })
    }

    private fun finishEditing(page: Navigation.Page) {
        if (page.window.view.findFocus()?.onCheckIsTextEditor() != true) return
        Go.send(Event.textUnmark(page.window.id))
        root.context.getSystemService(InputMethodManager::class.java)?.hideSoftInputFromWindow(root.windowToken, 0)
    }

    private fun selectRailTab(index: Int, compose: Boolean = false, reselect: Boolean = true) {
        val previous = tabs.selected
        if (previous != index || compose) {
            closeSearch()
            finishEditing(tabs.stacks[previous].pages.last())
        } else if (reselect) {
            closeSearch()
        }
        if (reselect && (previous == index || index == 1) && !compose) {
            Navigation.reveal(tabs.stacks[index].pages.first().window)
        }
        tabs.select(index)
        emit("railTab", index)
        Go.send(Event.tabSelected(tabs.id,index.toLong()))
    }

    private fun selectDestination(index: Int) {
        val previous = tabs.selected
        if (previous == index && pageSlide != null) return
        val old = tabs.stacks[previous]
        val next = tabs.stacks[index]
        val width = tabs.content.width.toFloat()
        if (previous == index || medium || wide || reduced || !ValueAnimator.areAnimatorsEnabled() ||
            width == 0f || old.pages.size > 1 || next.pages.size > 1) {
            pageSlide?.end()
            tabs.select(index)
            return
        }

        // Retarget the whole strip. During A -> B -> C, A may still cover
        // most of the viewport. A reversal reuses its exact on-screen offset.
        val offsets = tabs.stacks.filter { it.visibility == View.VISIBLE }.associateWith { it.translationX }.toMutableMap()
        val start = offsets.getOrPut(next) {
            if (index > previous) offsets.values.max() + width else offsets.values.min() - width
        }
        val previousSlide = pageSlide
        val slide = ValueAnimator.ofFloat(0f, 1f)
        pageSlide = slide
        previousSlide?.cancel()
        tabs.select(index)
        for ((stack, x) in offsets) {
            stack.translationX = x
            stack.visibility = View.VISIBLE
            stack.importantForAccessibility = if (stack === next) View.IMPORTANT_FOR_ACCESSIBILITY_AUTO
                else View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS
        }
        tabs.requestTransparentRegion(nav)
        slide.duration = 260
        slide.interpolator = PathInterpolator(.22f, .61f, .36f, 1f)
        slide.addUpdateListener {
            val shift = start * (it.animatedValue as Float)
            for ((stack, x) in offsets) stack.translationX = x - shift
        }
        slide.addListener(object : AnimatorListenerAdapter() {
            override fun onAnimationEnd(animation: Animator) {
                if (pageSlide !== animation) return
                pageSlide = null
                tabs.requestTransparentRegion(nav)
                for (stack in offsets.keys) {
                    if (stack !== tabs.stacks[tabs.selected]) stack.visibility = View.GONE
                    stack.importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_AUTO
                    stack.translationX = 0f
                }
            }
        })
        slide.start()
    }

    private fun arrange() {
        if (width == 0 || PluginHost.activity == null) return
        val b = HostImpl.bars
        val ink = if (medium) {
            if (lightCanvas) 0xff202023.toInt() else 0xfff2f2f3.toInt()
        } else if (lightCanvas) Color.BLACK else Color.WHITE
        val bg = canvasColor
        tabs.setBackgroundColor(bg)
        nav.setBackgroundColor(bg)
        val pushed = tabs.stacks[tabs.selected].pages.size > 1
        if (wide || medium || reduced || pushed) pageSlide?.end()
        val showNav = !wide && (medium || !pushed)
        if (wide || medium || reduced || !ValueAnimator.areAnimatorsEnabled() || !nav.isLaidOut) {
            navBarAnim?.cancel()
            navBarAnim = null
            navBarVisible = showNav
            nav.translationY = 0f
            nav.alpha = if (showNav) 1f else 0f
            nav.visibility = if (showNav) View.VISIBLE else View.GONE
        } else if (showNav != navBarVisible) {
            navBarVisible = showNav
            navBarAnim?.cancel()
            val travel = (nav.height.takeIf { it > 0 } ?: dp(64)).toFloat()
            val startT = if (nav.visibility == View.VISIBLE) nav.translationY else travel
            val endT = if (showNav) 0f else travel
            val startA = if (nav.visibility == View.VISIBLE) nav.alpha else 0f
            val endA = if (showNav) 1f else 0f
            if (showNav) {
                nav.visibility = View.VISIBLE
                nav.translationY = startT
                nav.alpha = startA
            }
            navBarAnim = ValueAnimator.ofFloat(0f, 1f).apply {
                duration = 220
                interpolator = PathInterpolator(.22f, .61f, .36f, 1f)
                addUpdateListener { a ->
                    val f = a.animatedValue as Float
                    nav.translationY = startT + (endT - startT) * f
                    nav.alpha = startA + (endA - startA) * f
                }
                addListener(object : AnimatorListenerAdapter() {
                    override fun onAnimationEnd(animation: Animator) {
                        if (navBarAnim !== animation) return
                        navBarAnim = null
                        if (!navBarVisible) {
                            nav.visibility = View.GONE
                            nav.translationY = 0f
                        }
                    }
                })
                start()
            }
        }
        val buttons = HostImpl.tappable
        val base = if (buttons.bottom > 0) b.bottom else 0
        tabs.setPadding(b.left,0,b.right,base)
        if (medium) nav.setPadding(0,b.top,0,b.bottom-base)
        else nav.setPadding(dp(24),dp(8),dp(20),dp(8)+b.bottom-base)
        val selected = if (tabs.stacks[2].consumesInsets) 2 else tabs.selected
        nav.select(selected, ink, !reduced)
        for (i in 0 until nav.childCount) {
            val v = nav.getChildAt(i)
            if (portraitRail && i == 0 && v is Destination) v.style(false, ink)
            if (v is ImageButton) {
                v.setColorFilter(if (medium) bg else ink)
                if (medium) v.background = GradientDrawable().apply { shape = GradientDrawable.OVAL; setColor(ink) }
            }
        }
        if (pageSlide == null) layoutSplit()
        for (s in tabs.stacks + detail) {
            for (p in s.pages) {
                p.toolbar?.minimumHeight = dp(56)
                p.toolbar?.setPadding(0,if (s.parent === tabs.content) b.top else 0,0,0)
                p.toolbar?.visibility = if (p.window.id == home.optLong("home")) View.GONE else View.VISIBLE
            }
        }
        HostImpl.updateBarColors(bg)
    }

    private fun layoutSplit() {
        val b = HostImpl.bars
        val fold = hinge?.takeIf { width >= 600 && it.left > dp(200) && it.right < root.width - dp(200) }
        val split = wide && tabs.selected == 0
        val left = tabs.stacks.first()
        val sidebarWidth = fold?.left?.minus(b.left) ?: dp(if (landscapePad) (width * .23).coerceIn(280.0,296.0) else (width * .25).coerceIn(280.0,304.0))
        val exposed = if (split) (sidebarWidth * sidebarProgress).roundToInt() else 0
        left.visibility = if (tabs.selected != 0 || split && !sidebar && sidebarAnimation == null) View.GONE else View.VISIBLE
        left.translationX = if (split) (exposed - sidebarWidth).toFloat() else 0f
        detail.visibility = if (split) View.VISIBLE else View.GONE
        fun place(s: View, w: Int, x: Int) {
            val lp = s.layoutParams as FrameLayout.LayoutParams
            if (lp.width != w || lp.leftMargin != x) {
                lp.width = w
                lp.leftMargin = x
                // Keep the EGL buffer stable through every animation frame.
                // HostWindow.covered reports the part outside the viewport.
                if (s === detail) lp.rightMargin = -x
                s.layoutParams = lp
            }
        }
        if (!canDrawList()) {
            drawer = false
            settleDrawer()
        } else if (reduced && drawerAnimation != null) settleDrawer()
        val drawerVisible = drawer || drawerAnimation != null
        val list = left.pages.first().view
        val book = medium && fold != null && tabs.selected == 0 && left.pages.size > 1
        left.splitRoot = book
        val railEnd = b.left + dp(72)
        val wasOpen = list.elevation > 0f
        if (book || drawerVisible || wasOpen) {
            list.visibility = if (book || drawerVisible || left.pages.size == 1) View.VISIBLE else View.INVISIBLE
            list.elevation = if (book || drawerVisible) dp(3).toFloat() else 0f
            shade.visibility = if (drawerVisible) View.VISIBLE else View.GONE
            if (drawerVisible) positionDrawer() else list.translationX = 0f
            place(list, when { book -> fold!!.left-railEnd; drawerVisible -> dp(304); else -> FILL },0)
        }
        for (p in left.pages.drop(1)) place(p.view,FILL,if (book) fold!!.right-railEnd else 0)
        place(left,if (split) sidebarWidth else FILL,0)
        place(detail,FILL,if (split && fold != null) fold.right-b.left else exposed)
    }

    private fun style(p: Navigation.Page) {
        val id = p.window.id
        val t = p.toolbar ?: return
        val header = headers[id]
        if (header != null) {
            if (header.has("title")) t.title = header.optString("title")
            t.subtitle = header.optString("subtitle")
        }
        t.setBackgroundColor(canvasColor)
        val ink = if (lightCanvas) Color.BLACK else Color.WHITE
        t.setTitleTextColor(ink)
        t.setSubtitleTextColor(ColorUtils.setAlphaComponent(ink,190))
        t.overflowIcon?.setTint(ink)
        t.navigationIcon?.setTint(ink)
        for (i in 0 until t.menu.size()) {
            val item = t.menu.getItem(i)
            item.iconTintList = android.content.res.ColorStateList.valueOf(ink)
            item.icon = item.icon?.mutate()?.apply { setTint(ink) }
        }
        if (id in terminals) {
            t.setOnClickListener { emit("terminalTitleTapped",id) }
            t.menu.clear()
            listOf("查找" to "find","新建终端" to "new","粘贴" to "paste","复制全部" to "copyAll","清屏" to "clear",
                "放大" to "zoomIn","缩小" to "zoomOut","恢复默认" to "zoomReset","上翻页" to "pageUp","下翻页" to "pageDown").forEach { (label,action) ->
                t.menu.add(label).setOnMenuItemClickListener {
                    emit("terminalMenuAction",mapOf("window" to id,"action" to action)); true
                }
            }
        }
    }

    private fun key(e: KeyEvent): Boolean {
        if (e.action != KeyEvent.ACTION_DOWN || e.isAltPressed || !(e.isCtrlPressed || e.isMetaPressed)) return false
        if (e.keyCode == KeyEvent.KEYCODE_ENTER || e.keyCode == KeyEvent.KEYCODE_NUMPAD_ENTER) return false
        val key = when(e.keyCode) {
            KeyEvent.KEYCODE_EQUALS, KeyEvent.KEYCODE_PLUS -> "+"
            else -> e.getUnicodeChar(0).toChar().lowercase()
        }
        val shortcut = home.getJSONArray("shortcuts").objects().firstOrNull {
            it.getString("key") == key && (key == "+" || it.optBoolean("shift") == e.isShiftPressed)
        } ?: return false
        val source = if (wide && detail.isShown) detail.pages.last().window else HostImpl.front() ?: return false
        emit("navigationShortcut",mapOf("action" to shortcut.getString("action"),"window" to source.id))
        return true
    }

    private fun closeSearch() {
        search?.let { field ->
            field.context.getSystemService(InputMethodManager::class.java)?.hideSoftInputFromWindow(field.windowToken,0)
            search = null
            searchAnim?.cancel()
            searchAnim = null
            emit("searchActive",false)
            if (reduced || !ValueAnimator.areAnimatorsEnabled() || !field.isLaidOut) {
                (field.parent as? ViewGroup)?.removeView(field)
                return
            }
            field.pivotX = field.width.toFloat()
            field.pivotY = field.height / 2f
            val anim = ValueAnimator.ofFloat(1f, 0f)
            searchAnim = anim
            anim.duration = 200
            anim.interpolator = PathInterpolator(.22f, .61f, .36f, 1f)
            anim.addUpdateListener { a ->
                val f = a.animatedValue as Float
                field.alpha = f
                field.scaleX = 0.86f + 0.14f * f
                field.translationY = -dp(6) * (1f - f)
            }
            anim.addListener(object : AnimatorListenerAdapter() {
                override fun onAnimationEnd(animation: Animator) {
                    if (searchAnim === animation) searchAnim = null
                    (field.parent as? ViewGroup)?.removeView(field)
                }
            })
            anim.start()
        }
    }

    private fun toggleSearch() {
        if (search != null) { closeSearch(); return }
        tabs.select(0)
        showSidebar(true)
        val stack = tabs.stacks.first()
        val capsule = GradientDrawable().apply {
            setColor(canvasColor)
            cornerRadius = dp(22).toFloat()
            setStroke(dp(1), if (lightCanvas) 0x1818181b else 0x22ffffff)
        }
        val field = EditText(stack.context).apply {
            hint = "搜索会话"
            isSingleLine = true
            background = capsule
            setPadding(dp(16), 0, dp(16), 0)
            imeOptions = EditorInfo.IME_ACTION_SEARCH
            setOnEditorActionListener { _,_,_ -> emit("searchSubmit"); true }
            setOnKeyListener { _,code,event ->
                if (event.action != KeyEvent.ACTION_DOWN) false else when(code) {
                    KeyEvent.KEYCODE_ESCAPE,KeyEvent.KEYCODE_BACK -> { closeSearch(); true }
                    KeyEvent.KEYCODE_DPAD_UP,KeyEvent.KEYCODE_DPAD_DOWN -> { emit("searchMove",if (code == KeyEvent.KEYCODE_DPAD_UP) -1 else 1); true }
                    else -> false
                }
            }
            doAfterTextChanged { emit("searchQuery",it.toString()) }
        }
        search = field
        stack.addView(field,FrameLayout.LayoutParams(FILL,dp(44)).apply {
            topMargin = HostImpl.bars.top + dp(4)
            marginStart = dp(12)
            marginEnd = dp(12)
        })
        emit("searchActive",true)
        if (!reduced && ValueAnimator.areAnimatorsEnabled()) {
            field.alpha = 0f
            field.scaleX = 0.86f
            field.translationY = -dp(6).toFloat()
            field.post {
                if (search !== field) return@post
                field.pivotX = field.width.toFloat()
                field.pivotY = field.height / 2f
                searchAnim?.cancel()
                searchAnim = ValueAnimator.ofFloat(0f, 1f).apply {
                    duration = 230
                    interpolator = PathInterpolator(.22f, .61f, .36f, 1f)
                    addUpdateListener { a ->
                        val f = a.animatedValue as Float
                        field.alpha = f
                        field.scaleX = 0.86f + 0.14f * f
                        field.translationY = -dp(6) * (1f - f)
                    }
                    addListener(object : AnimatorListenerAdapter() {
                        override fun onAnimationEnd(animation: Animator) {
                            if (searchAnim === animation) searchAnim = null
                        }
                    })
                    start()
                }
            }
        }
        field.requestFocus()
        field.post { field.context.getSystemService(InputMethodManager::class.java)?.showSoftInput(field,0) }
    }

    private fun showSettings() {
        val stack = tabs.stacks[2]
        if (stack.parent !== tabs.content) return
        tabs.content.removeView(stack)
        stack.visibility = View.VISIBLE
        showForm(stack,JSONObject().put("window",stack.pages.first().window.id).put("title","设置"),true)
    }

    private fun showForm(stack: Navigation.Stack,args: JSONObject,settings: Boolean=false) {
        val id = args.getLong("window")
        val dialog = Dialog(activity)
        forms[id] = dialog
        dialog.requestWindowFeature(Window.FEATURE_NO_TITLE)
        val box = FrameLayout(activity)
        stack.consumesInsets = true
        stack.pages.forEach { it.toolbar?.setPadding(0,0,0,0) }
        box.addView(stack,FrameLayout.LayoutParams(FILL,FILL,Gravity.CENTER))
        dialog.setContentView(box)
        box.observeInsets({stack.pages.lastOrNull()?.window}) { bars, ime, _ ->
            box.setPadding(bars.left,bars.top,bars.right,maxOf(bars.bottom,ime.bottom))
        }
        val bar = stack.pages.first().toolbar
        bar?.setNavigationIcon(android.R.drawable.ic_menu_close_clear_cancel)
        bar?.setNavigationOnClickListener { dialog.dismiss() }
        dialog.setOnKeyListener { _,code,e ->
            when {
                code == KeyEvent.KEYCODE_BACK && stack.pages.size > 1 -> {
                    if (e.action == KeyEvent.ACTION_UP) Navigation.pop(stack.pages.last().window,true)
                    true
                }
                code == KeyEvent.KEYCODE_BACK -> false
                else -> key(e)
            }
        }
        dialog.setOnDismissListener {
            forms.remove(id)
            stack.pages.firstOrNull()?.let { Navigation.reveal(it.window) }
            box.removeView(stack)
            stack.consumesInsets = false
            if (settings) {
                bar?.navigationIcon = null
                stack.visibility = View.GONE
                tabs.content.addView(stack)
                if (portraitRail) selectRailTab(2, reselect = false) else tabs.select(tabs.selected)
            } else emit("formDismissed",id)
        }
        dialog.present()
        if (settings) arrange()
        dialog.window?.setLayout(minOf(dp(args.optInt("width",560)),root.width),minOf(dp(args.optInt("height",560)),root.height))
        if (!reduced && ValueAnimator.areAnimatorsEnabled()) {
            val phoneSheet = !wide && !medium
            box.alpha = 0f
            if (phoneSheet) {
                box.translationY = dp(48).toFloat()
            } else {
                box.scaleX = 0.94f
                box.scaleY = 0.94f
            }
            box.animate()
                .alpha(1f)
                .translationY(0f)
                .scaleX(1f)
                .scaleY(1f)
                .setDuration(if (phoneSheet) 300 else 220)
                .setInterpolator(PathInterpolator(.32f, .72f, 0f, 1f))
                .start()
        }
    }

    override fun call(method: String,args: JSONObject,reply: PluginReply) {
        val id = args.optLong("window")
        val w = window(id)
        when (method) {
            "appUpdateInfo", "verifyAppUpdate", "installAppUpdate" -> return ShiojiAppUpdate.call(method, args, reply)
            "watchNetwork" -> network
            "configureHome" -> configure(args)
            "configurePage","conversationTitle","configureTerminalPage","updateTerminalTitle" -> {
                headers[id] = args
                if (method == "configureTerminalPage") terminals += id
                Navigation.stack(id)?.pages?.firstOrNull { it.window.id == id }?.let(::style)
            }
            "selectTab" -> {
                pageSlide?.end()
                val index = args.getInt("index")
                if (portraitRail) selectRailTab(index, reselect = false)
                else if (medium && index == 2) showSettings() else tabs.select(index)
            }
            "showPage" -> w?.let { setDrawer(false); Navigation.reveal(it) }
            "popPage" -> w?.let { Navigation.pop(it,false) }
            "tabMotion" -> {
                reduced = args.optBoolean("reduceMotion")
                if (reduced) { sidebarAnimation?.end(); arrange() }
            }
            "tabsHidden" -> arrange()
            "attentionSource" -> return reply.success(w?.view?.isShown == true && Navigation.stack(id)?.pages?.lastOrNull()?.window == w)
            "toggleSidebar","hideSidebar","showSidebar" -> {
                showSidebar(when(method) { "toggleSidebar" -> !sidebar; "showSidebar" -> true; else -> false })
            }
            "presentForm" -> {
                val title = if (args.optBoolean("hideBar")) null else args.optString("title","新建会话")
                showForm(Navigation.mount(requireNotNull(w),title),args)
            }
            "dismissForm" -> forms[id]?.dismiss()
            "search" -> toggleSearch()
            "closeSearch" -> closeSearch()
            "resetDeviceNavigation" -> {
                forms.values.toList().forEach { it.dismiss() }
                val roots = args.getJSONArray("roots")
                for (i in 0 until roots.length()) window(roots.getLong(i))?.let { Navigation.reveal(it) }
            }
            "notificationSettings" -> {
                val allowed = activity.getSystemService(NotificationManager::class.java)?.areNotificationsEnabled() == true
                return reply.success(mapOf("authorization" to if (allowed) "allowed" else "denied"))
            }
            "authorizeNotifications" -> if (Build.VERSION.SDK_INT >= 33) {
                PluginHost.requestPermissions(arrayOf(android.Manifest.permission.POST_NOTIFICATIONS)) {
                    if (it) reply.success(null) else reply.failure(PluginFailure("NotificationsDenied","请在系统设置中允许通知"))
                }
                return
            }
            "openNotificationSettings" -> activity.startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                .putExtra(Settings.EXTRA_APP_PACKAGE,activity.packageName))
            "openForwardedPage","openAgentAuthorization" -> {
                val uri = Uri.parse(args.getString("url"))
                val valid = if (method == "openAgentAuthorization") uri.scheme == "https" && !uri.host.isNullOrEmpty()
                    else uri.scheme in listOf("http","https") && uri.host in listOf("127.0.0.1","localhost","[::1]")
                if (!valid || uri.userInfo != null || w?.view?.isShown != true) throw PluginFailure("InvalidURL","无法打开此页面")
                CustomTabsIntent.Builder().build().launchUrl(activity,uri)
            }
            "confirmAction","confirmArchiveDeletion","confirmWorkspaceArchive","confirmDevicePathRemoval","confirmStorageCleanup" -> {
                if (w?.view?.isShown != true) return reply.success(false)
                val label = when(method) {
                    "confirmArchiveDeletion" -> "彻底删除"
                    "confirmStorageCleanup" -> "清理"
                    "confirmWorkspaceArchive" -> "归档"
                    "confirmDevicePathRemoval" -> "移除"
                    else -> args.optString("confirmTitle","确认")
                }
                MaterialAlertDialogBuilder(Navigation.material(activity)).setTitle(args.getString("title"))
                    .setMessage(args.getString("detail")).setPositiveButton(label) { _,_ -> reply.success(w.view.isShown) }
                    .setNegativeButton("取消") { _,_ -> reply.success(false) }
                    .setOnCancelListener { reply.success(false) }.create().present()
                return
            }
            "rowContextMenus","fitContextPreview","mountContextPreview" -> menus.call(method,args)
            "reorderNavigation" -> return reorderDialog(args,reply)
            "composerAttachments" -> return attachments(args,reply)
            "thumbnail","quickLook","openSystemFile","beginLinkExport","finishLinkExport" -> return files.call(method,args,reply)
            else -> throw PluginFailure("Unsupported",method)
        }
        reply.success(null)
    }
}
