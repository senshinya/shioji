package dev.mygo

import android.app.*
import android.content.*
import android.graphics.*
import android.graphics.pdf.PdfRenderer
import android.net.Uri
import android.os.*
import android.util.Base64
import android.view.*
import android.widget.*
import androidx.core.content.FileProvider
import com.google.android.material.dialog.MaterialAlertDialogBuilder
import java.io.*
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicInteger
import java.util.UUID
import org.json.JSONObject
import kotlin.math.sqrt

internal class ShiojiFileBridge {
    private val main = Handler(Looper.getMainLooper())
    private val io = Executors.newSingleThreadExecutor()
    private var pending: String? = null
    private var progress: Dialog? = null
    private val ctx get() = PluginHost.context

    fun call(method: String,args: JSONObject,reply: PluginReply) {
        val id = args.optString("id")
        val path = args.optString("path")
        when (method) {
            "beginLinkExport" -> {
                pending = id
                main.postDelayed({
                    if (pending == id && PluginHost.activity != null) {
                        progress = MaterialAlertDialogBuilder(Navigation.material(activity)).setTitle("正在读取链接")
                            .setView(ProgressBar(activity)).setNegativeButton("取消") { _,_ -> emit("linkExportCanceled",id) }
                            .setOnCancelListener { emit("linkExportCanceled",id) }.create().also { it.present() }
                    }
                },350)
                reply.success(null)
            }
            "finishLinkExport" -> {
                if (pending != id) return reply.success(null)
                pending = null
                progress?.dismiss()
                progress = null
                if (args.has("problem")) reply.failure(PluginFailure("Download",args.getString("problem")))
                else if (path.isEmpty()) reply.success(null)
                else export(File(path),"application/octet-stream",reply)
            }
            "thumbnail" -> io.execute {
                try {
                    val bitmap = decode(File(path),512)
                    val bytes = ByteArrayOutputStream()
                    bitmap.compress(Bitmap.CompressFormat.PNG,100,bytes)
                    bitmap.recycle()
                    reply.success(Base64.encodeToString(bytes.toByteArray(),Base64.NO_WRAP))
                } catch (_: Exception) { reply.failure(PluginFailure("Thumbnail","无法读取图片")) }
            }
            "quickLook","openSystemFile" -> {
                val system = method == "openSystemFile"
                val owner = window(args.getLong("window")) ?: return reply.success(false)
                val name = HostImpl.safeName(args.optString("name"))
                val mime = args.optString("mime").substringBefore(';').ifEmpty {
                    android.webkit.MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substringAfterLast('.').lowercase()) ?: "application/octet-stream"
                }
                io.execute {
                    try {
                        val cache = File(ctx.cacheDir,"previews").apply { mkdirs() }
                        cache.listFiles()?.filter { System.currentTimeMillis()-it.lastModified() > 86400000 }?.forEach { it.deleteRecursively() }
                        val copy = File(File(cache,UUID.randomUUID().toString()),name)
                        File(path).copyTo(copy)
                        main.post {
                            if (PluginHost.activity == null || !owner.view.isShown) { io.execute { copy.delete() }; reply.success(false); return@post }
                            when {
                                !system && (mime=="application/pdf" || name.endsWith(".pdf",true)) -> preview(copy,true)
                                !system && mime.startsWith("image/") -> preview(copy,false)
                                else -> {
                                    val uri = FileProvider.getUriForFile(ctx,ctx.packageName+".mygo.files",copy)
                                    val intent = Intent(Intent.ACTION_VIEW).setDataAndType(uri,mime).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                                    try { activity.startActivity(intent) }
                                    catch (_: ActivityNotFoundException) { if (system) reply.failure(PluginFailure("OpenFile","没有可打开此文件的应用")) else export(copy,mime,reply); return@post }
                                    catch (_: SecurityException) { if (system) reply.failure(PluginFailure("OpenFile","没有可打开此文件的应用")) else export(copy,mime,reply); return@post }
                                }
                            }
                            reply.success(true)
                        }
                    } catch (_: Exception) { reply.failure(PluginFailure("Preview","无法读取预览文件")) }
                }
            }
        }
    }

    private fun export(file: File,mime: String,reply: PluginReply) {
        val intent = Intent(Intent.ACTION_CREATE_DOCUMENT).setType(mime).addCategory(Intent.CATEGORY_OPENABLE).putExtra(Intent.EXTRA_TITLE,file.name)
        PluginHost.startForResult(intent) { code,data ->
            val uri = data?.data
            if (code != Activity.RESULT_OK || uri == null) reply.success(true)
            else io.execute {
                try {
                    file.inputStream().use { input -> requireNotNull(ctx.contentResolver.openOutputStream(uri)).use { input.copyTo(it) } }
                    reply.success(true)
                } catch (_: Exception) { reply.failure(PluginFailure("Export","保存文件失败")) }
            }
        }
    }

    private fun decode(file: File,side: Int): Bitmap =
        ImageDecoder.decodeBitmap(ImageDecoder.createSource(file)) { decoder,info,_ ->
            decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
            val size = info.size
            val ratio = minOf(1.0,side.toDouble()/maxOf(size.width,size.height))
            decoder.setTargetSize(maxOf(1,(size.width*ratio).toInt()),maxOf(1,(size.height*ratio).toInt()))
        }

    private fun preview(file: File,pdf: Boolean) {
        val a = activity
        val dialog = Dialog(a,android.R.style.Theme_Material_NoActionBar)
        val container = LinearLayout(a).apply { orientation=LinearLayout.VERTICAL; setBackgroundColor(Color.BLACK) }
        val controls = LinearLayout(a).apply { gravity = Gravity.CENTER }
        val scroll = ScrollView(a)
        val horizontal = HorizontalScrollView(a)
        val content = ImageView(a).apply { adjustViewBounds=true; contentDescription=file.name }
        val pageLabel = TextView(a)
        var page = 0
        var count = 1
        var zoom = 1.0
        val generation = AtomicInteger()
        fun render() {
            val serial = generation.incrementAndGet()
            val index = page
            val target = (HostImpl.root.width*zoom).toInt()
            io.execute {
                if (generation.get() != serial) return@execute
                try {
                    val bitmap = if (!pdf) decode(file,4096) else {
                        PdfRenderer(ParcelFileDescriptor.open(file,ParcelFileDescriptor.MODE_READ_ONLY)).use { renderer ->
                            val pages = renderer.pageCount
                            main.post { count = pages }
                            renderer.openPage(index).use { p ->
                                val ratio = minOf(target.toDouble()/p.width,sqrt(12000000.0/p.width/p.height),8192.0/maxOf(p.width,p.height))
                                Bitmap.createBitmap(maxOf(1,(p.width*ratio).toInt()),maxOf(1,(p.height*ratio).toInt()),Bitmap.Config.ARGB_8888).also {
                                    it.eraseColor(Color.WHITE)
                                    p.render(it,null,null,PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                                }
                            }
                        }
                    }
                    main.post {
                        if (generation.get() != serial) { bitmap.recycle(); return@post }
                        content.layoutParams = content.layoutParams.apply { width=target; height=(target.toDouble()*bitmap.height/bitmap.width).toInt() }
                        content.setImageBitmap(bitmap)
                        pageLabel.text = "${page+1} / $count"
                    }
                } catch (_: Exception) { main.post { if (generation.get()==serial) pageLabel.text="无法预览" } }
            }
        }
        fun button(title: String,action: () -> Unit) {
            controls.addView(Button(a).apply { text=title; minWidth=0; minimumWidth=0; setOnClickListener { action() } })
        }
        button("关闭") { dialog.dismiss() }
        if (pdf) button("‹") { if (page>0) { page--; render(); scroll.scrollTo(0,0) } }
        controls.addView(pageLabel)
        if (pdf) button("›") { if (page+1<count) { page++; render(); scroll.scrollTo(0,0) } }
        button("−") { zoom=maxOf(1.0,zoom/1.5); render() }
        button("+") { zoom=minOf(4.0,zoom*1.5); render() }
        horizontal.addView(content)
        scroll.addView(horizontal)
        container.addView(controls,-1,-2)
        container.addView(scroll,-1,-1)
        container.observeInsets({null}) { bars,_,_ -> container.setPadding(bars.left,bars.top,bars.right,bars.bottom) }
        dialog.setContentView(container)
        dialog.setOnDismissListener { generation.incrementAndGet(); content.setImageDrawable(null); io.execute { file.parentFile?.deleteRecursively() } }
        dialog.show()
        dialog.window?.edgeToEdge(false)
        render()
    }
}
