package dev.mygo

import android.view.*
import android.widget.*
import com.google.android.material.dialog.MaterialAlertDialogBuilder
import org.json.JSONArray
import org.json.JSONObject
import java.util.UUID

internal class ShiojiContextMenus {
    var icons = JSONObject()
    private val frames = mutableMapOf<Long,JSONObject>()
    private val previews = mutableMapOf<String,FrameLayout>()

    fun forget(id: Long) { frames.remove(id) }

    private fun send(id: Long,row: JSONObject,action: String,request: String="") {
        emit("rowContextAction",mapOf("window" to id,"key" to row.getString("key"),"action" to action,"request" to request))
    }
    private fun hit(rect: JSONArray,x: Float,y: Float): Boolean {
        val l = dp(rect.getDouble(0))
        val t = dp(rect.getDouble(1))
        return x >= l && y >= t && x < l + dp(rect.getDouble(2)) && y < t + dp(rect.getDouble(3))
    }

    fun call(method: String,args: JSONObject) {
        val id = args.getLong("window")
        val owner = window(id) as? SurfaceWindow ?: return
        if (method != "rowContextMenus") {
            val box = previews[args.getString("request")] ?: return
            if (method == "mountContextPreview") {
                val view = window(args.getLong("preview"))?.view ?: return
                box.addView(view)
            } else box.layoutParams = box.layoutParams.apply { height = dp(args.getDouble("height")).coerceIn(dp(80),HostImpl.root.height/2) }
            return
        }
        if ((frames[id]?.optLong("sequence") ?: 0) >= args.getLong("sequence")) return
        frames[id] = args
        if (owner.observeTouch != null) return
        val detector = GestureDetector(owner.context,object : GestureDetector.SimpleOnGestureListener() {
            override fun onDown(e: MotionEvent) = true
            override fun onLongPress(e: MotionEvent) {
                val f = frames[id] ?: return
                val excluded = f.optJSONArray("excluded")
                if (excluded != null && (0 until excluded.length()).any { hit(excluded.getJSONArray(it),e.x,e.y) }) return
                val row = f.optJSONArray("rows")?.objects()?.lastOrNull { hit(it.getJSONArray("rect"),e.x,e.y) } ?: return
                if (!owner.view.isShown) return
                owner.view.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS)
                val cancel = MotionEvent.obtain(e).apply { action = MotionEvent.ACTION_CANCEL }
                owner.view.dispatchTouchEvent(cancel)
                cancel.recycle()
                show(owner,row,e.x/HostImpl.density.toDouble(),e.y/HostImpl.density.toDouble())
            }
        })
        owner.observeTouch = { detector.onTouchEvent(it) }
        owner.rowActions = { node ->
            val row = frames[id]?.optJSONArray("rows")?.objects()?.firstOrNull { it.optString("node") == node.id.toString() }
            row?.optJSONArray("commands")?.objects()?.filterNot { it.optBoolean("disabled") }?.map {
                it.getString("title") to { send(id,row,it.getString("id")) }
            }.orEmpty()
        }
    }

    private fun show(owner: HostWindow,row: JSONObject,x: Double,y: Double) {
        val id = owner.id
        val request = UUID.randomUUID().toString()
        val commands = row.optJSONArray("commands")?.objects().orEmpty()
        val items = JSONArray()
        val preview = row.optBoolean("preview")
        val message = row.optJSONObject("message")
        if (preview || message != null) items.put(JSONObject().put("ID",1).put("Label","预览"))
        commands.forEachIndexed { i,c ->
            items.put(JSONObject().put("ID",i+2).put("Label",c.getString("title"))
                .put("Destructive",c.optBoolean("destructive")).put("Enabled",!c.optBoolean("disabled"))
                .put("Icon",icons.optString(c.optString("symbol")).takeIf { it.isNotEmpty() }?.let { JSONObject().put("PNG",it).put("Template",true) }))
        }
        anchoredMenu(owner.view,x,y,items) { item ->
            if (item > 1) send(id,row,commands[item.toInt()-2].getString("id"))
            if (item != 1L) return@anchoredMenu
            val builder = MaterialAlertDialogBuilder(Navigation.material(activity)).setNegativeButton("关闭",null)
            if (preview) {
                val box = FrameLayout(activity).apply { minimumHeight=dp(180) }
                previews[request] = box
                builder.setView(box).setPositiveButton("打开") { _,_ -> send(id,row,"open") }
                builder.setOnDismissListener {
                    previews.remove(request)
                    box.removeAllViews()
                    send(id,row,"closePreview",request)
                }
                send(id,row,"preview",request)
            } else if (message != null) {
                val names = message.optJSONArray("attachments")
                builder.setMessage(message.optString("text") + (names?.let { a -> (0 until a.length()).joinToString("") { "\n"+a.getString(it) } } ?: ""))
            }
            builder.create().present()
        }
    }
}
