package dev.mygo

import android.graphics.BitmapFactory
import android.graphics.Color
import android.graphics.drawable.GradientDrawable
import android.util.Base64
import android.view.Gravity
import android.view.View
import android.widget.*
import android.view.ViewGroup.LayoutParams.WRAP_CONTENT
import org.json.JSONArray
import androidx.core.graphics.ColorUtils

internal fun dp(value: Number) = (value.toDouble() * HostImpl.density + .5).toInt()

// The host may be in a dialog. Position in its own window, using its token.
internal fun anchoredMenu(host: View, x: Double, y: Double, items: JSONArray, done: (Long) -> Unit) {
    val context = Navigation.material(host.context)
    val background = HostImpl.themeColor(android.R.attr.colorBackground)
    val ink = if (ColorUtils.calculateLuminance(background) > .45) Color.BLACK else Color.WHITE
    val location = IntArray(2)
    host.getLocationInWindow(location)
    val list = LinearLayout(context).apply {
        orientation = LinearLayout.VERTICAL
        setPadding(dp(4), dp(4), dp(4), dp(4))
    }
    val scroller = ScrollView(context).apply { addView(list) }
    val root = host.rootView
    val width = minOf(dp(282), root.width - dp(16)).coerceAtLeast(1)
    val pop = PopupWindow(scroller, width, WRAP_CONTENT, true).apply {
        isOutsideTouchable = true
        elevation = dp(8).toFloat()
        setBackgroundDrawable(GradientDrawable().also { it.cornerRadius = dp(14).toFloat(); it.setColor(background) })
    }
    var selected = 0L
    pop.setOnDismissListener { done(selected) }
    fun show(entries: JSONArray, up: (() -> Unit)? = null) {
        list.removeAllViews()
        if (up != null) list.addView(TextView(context).apply {
            text = "‹  返回"
            setPadding(dp(14),dp(12),dp(14),dp(12))
            setOnClickListener { up() }
        })
        for (i in 0 until entries.length()) {
            val item = entries.getJSONObject(i)
            if (!item.optBoolean("Visible", true)) continue
            if (item.optInt("Type") == 1) {
                list.addView(View(context).apply { setBackgroundColor(0x23808080) }, -1, 1)
                continue
            }
            val sub = item.optJSONObject("Submenu")?.optJSONArray("Items")
            val row = LinearLayout(context).apply {
                gravity = Gravity.CENTER_VERTICAL
                minimumHeight = dp(44)
                setPadding(dp(10),dp(7),dp(10),dp(7))
                isEnabled = item.optBoolean("Enabled",true)
                if (!isEnabled) alpha = .45f
                setBackgroundResource(android.R.drawable.list_selector_background)
                setOnClickListener {
                    if (sub != null) show(sub) { show(entries, up) }
                    else { selected = item.getLong("ID"); pop.dismiss() }
                }
            }
            val color = if (item.optBoolean("Destructive")) Color.rgb(222,60,55) else ink
            val icon = item.optJSONObject("Icon")
            if (icon != null && !icon.isNull("PNG")) {
                val bytes = Base64.decode(icon.getString("PNG"), Base64.DEFAULT)
                row.addView(ImageView(context).apply {
                    setImageBitmap(BitmapFactory.decodeByteArray(bytes,0,bytes.size))
                    if (icon.optBoolean("Template")) setColorFilter(color)
                },dp(19),dp(19))
            }
            val labels = LinearLayout(context).apply { orientation = LinearLayout.VERTICAL; setPadding(dp(8),0,dp(8),0) }
            row.addView(labels,LinearLayout.LayoutParams(0,WRAP_CONTENT,1f))
            for (key in listOf("Label","Subtitle")) {
                val value = item.optString(key)
                if (value.isNotEmpty()) labels.addView(TextView(context).apply {
                    text = value
                    textSize = if (key == "Label") 15f else 12f
                    setTextColor(color)
                    if (key == "Subtitle") alpha = .65f
                })
            }
            row.addView(TextView(context).apply {
                text = if (sub != null) "›" else if (item.optBoolean("Checked")) "✓" else item.optString("Badge")
            })
            list.addView(row)
        }
        val bars = root.rootWindowInsets?.let { androidx.core.view.WindowInsetsCompat.toWindowInsetsCompat(it, root)
            .getInsets(androidx.core.view.WindowInsetsCompat.Type.systemBars() or androidx.core.view.WindowInsetsCompat.Type.ime()) }
        val top = (bars?.top ?: 0) + dp(6)
        val bottom = root.height - (bars?.bottom ?: 0) - dp(6)
        scroller.measure(View.MeasureSpec.makeMeasureSpec(width,View.MeasureSpec.EXACTLY),
            View.MeasureSpec.makeMeasureSpec(maxOf(1,bottom-top),View.MeasureSpec.AT_MOST))
        val left = (location[0]+dp(x)).coerceIn(0,maxOf(0,root.width-width))
        val at = (location[1]+dp(y)).coerceIn(top,maxOf(top,bottom-scroller.measuredHeight))
        if (pop.isShowing) pop.update(left,at,width,scroller.measuredHeight)
        else {
            pop.height = scroller.measuredHeight
            pop.showAtLocation(host, Gravity.TOP or Gravity.LEFT,left,at)
        }
    }
    show(items)
}
