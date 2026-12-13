package dev.mygo

import android.content.ClipboardManager
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.net.Uri
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts.PickMultipleVisualMedia
import androidx.activity.result.contract.ActivityResultContracts.PickVisualMedia
import java.io.File
import kotlin.math.sqrt
import org.json.JSONArray
import org.json.JSONObject

internal fun attachments(args: JSONObject, reply: PluginReply) {
    val view = window(args.getLong("window"))?.view ?: return reply.success(null)
    val rect = args.getJSONArray("rect")
    val limit = args.getInt("photoLimit").coerceIn(0,8)
    val entries = JSONArray()
    listOf("文件与 Skill 引用","从相册选择图片","从文件选择附件","粘贴").forEachIndexed { i,label ->
        entries.put(JSONObject().put("ID",i+1).put("Label",label).put("Enabled",limit>0 || i==0 || i==3))
    }
    anchoredMenu(view,rect.getDouble(0),rect.getDouble(1),entries) { id ->
        when (id) {
            1L -> reply.success(mapOf("action" to "reference"))
            2L -> {
                val request = PickVisualMediaRequest.Builder().setMediaType(PickVisualMedia.ImageOnly)
                    .setOrderedSelection(true).build()
                if (limit == 1) {
                    val picker = PickVisualMedia()
                    PluginHost.startForResult(picker.createIntent(activity,request)) { code,data ->
                        stageImages(listOfNotNull(picker.parseResult(code,data)),reply)
                    }
                } else {
                    val picker = PickMultipleVisualMedia(limit)
                    PluginHost.startForResult(picker.createIntent(activity,request)) { code,data ->
                        stageImages(picker.parseResult(code,data).take(limit),reply)
                    }
                }
            }
            3L -> reply.success(mapOf("action" to "file"))
            4L -> {
                val item = activity.getSystemService(ClipboardManager::class.java)?.primaryClip?.getItemAt(0)
                val uri = item?.uri
                when {
                    uri?.scheme == "content" && limit > 0 -> stageImages(listOf(uri),reply)
                    item?.text != null -> reply.success(mapOf("action" to "text","text" to item.text.toString()))
                    else -> reply.success(null)
                }
            }
            else -> reply.success(null)
        }
    }
}

private fun stageImages(uris: List<Uri>,reply: PluginReply) {
    if (uris.isEmpty()) return reply.success(null)
    val ctx = PluginHost.context
    Thread {
        val photos = JSONArray()
        for ((index,uri) in uris.withIndex()) {
            var file: File? = null
            try {
                val bitmap = ImageDecoder.decodeBitmap(ImageDecoder.createSource(ctx.contentResolver,uri)) { decoder,info,_ ->
                    val s = info.size
                    val ratio = minOf(1.0,sqrt(16000000.0/s.width/s.height))
                    decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
                    decoder.setTargetSize(maxOf(1,(s.width*ratio).toInt()),maxOf(1,(s.height*ratio).toInt()))
                }
                try {
                    val alpha = bitmap.hasAlpha()
                    val ext = if (alpha) ".png" else ".jpg"
                    val dest = File.createTempFile("photo-",ext,ctx.cacheDir)
                    file = dest
                    for (quality in listOf(91,80,65)) {
                        dest.outputStream().use { check(bitmap.compress(if (alpha) Bitmap.CompressFormat.PNG else Bitmap.CompressFormat.JPEG,quality,it)) }
                        if (dest.length() <= 8L*1024*1024 || alpha) break
                    }
                    check(dest.length() in 1..8L*1024*1024)
                    photos.put(JSONObject().put("path",dest.absolutePath).put("name","图片${index+1}$ext"))
                } finally { bitmap.recycle() }
            } catch (_: Exception) { file?.delete() }
        }
        if (photos.length()==0) reply.failure(PluginFailure("ImageUnavailable","无法读取图片或图片超过 8 MiB"))
        else reply.success(JSONObject().put("action","photos").put("photos",photos)
            .put("warning",if (photos.length()<uris.size) "部分图片无法读取或超过 8 MiB" else ""))
    }.start()
}
