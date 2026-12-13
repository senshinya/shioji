package dev.mygo

import android.view.KeyEvent
import android.view.ViewGroup
import android.widget.TextView
import androidx.recyclerview.widget.ItemTouchHelper
import androidx.recyclerview.widget.LinearLayoutManager
import androidx.recyclerview.widget.RecyclerView
import com.google.android.material.dialog.MaterialAlertDialogBuilder
import org.json.JSONObject

internal fun reorderDialog(args: JSONObject,reply: PluginReply) {
    val rows = args.getJSONArray("rows")
    val order = MutableList(rows.length()) { it }
    val list = RecyclerView(activity).apply { layoutManager = LinearLayoutManager(activity) }
    fun move(from: Int,to: Int): Boolean {
        if (from !in order.indices || to !in order.indices) return false
        order.add(to,order.removeAt(from))
        list.adapter?.notifyItemMoved(from,to)
        list.scrollToPosition(to)
        return true
    }
    class Row(val label: TextView): RecyclerView.ViewHolder(label)
    list.adapter = object : RecyclerView.Adapter<Row>() {
        override fun getItemCount() = order.size
        override fun onCreateViewHolder(parent: ViewGroup,type: Int): Row {
            val label = TextView(parent.context).apply {
                isFocusable = true
                layoutParams = RecyclerView.LayoutParams(-1,-2)
                setPadding(dp(22),dp(14),dp(22),dp(14))
                setBackgroundResource(android.R.drawable.list_selector_background)
            }
            val row = Row(label)
            label.setOnKeyListener { _,code,e ->
                val i = row.bindingAdapterPosition
                e.isAltPressed && e.action == KeyEvent.ACTION_DOWN && when (code) {
                    KeyEvent.KEYCODE_DPAD_UP -> move(i,i-1)
                    KeyEvent.KEYCODE_DPAD_DOWN -> move(i,i+1)
                    else -> false
                }
            }
            return row
        }
        override fun onBindViewHolder(holder: Row,i: Int) {
            val item = rows.getJSONObject(order[i])
            holder.label.text = "≡    " + item.getString("title") + item.optString("detail").let { if (it.isBlank()) "" else "\n$it" }
        }
    }
    ItemTouchHelper(object : ItemTouchHelper.SimpleCallback(ItemTouchHelper.UP or ItemTouchHelper.DOWN,0) {
        override fun onMove(v: RecyclerView,a: RecyclerView.ViewHolder,b: RecyclerView.ViewHolder) = move(a.bindingAdapterPosition,b.bindingAdapterPosition)
        override fun onSwiped(v: RecyclerView.ViewHolder,direction: Int) {}
    }).attachToRecyclerView(list)
    MaterialAlertDialogBuilder(Navigation.material(activity)).setTitle(args.getString("title")).setView(list)
        .setPositiveButton("完成") { _,_ -> reply.success(order) }
        .setNegativeButton("取消") { _,_ -> reply.success(null) }.setOnCancelListener { reply.success(null) }.create().present()
}
