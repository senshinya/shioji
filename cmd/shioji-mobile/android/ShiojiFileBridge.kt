package dev.mygo

import android.animation.Animator
import android.animation.AnimatorListenerAdapter
import android.animation.ValueAnimator
import android.app.*
import android.content.*
import android.graphics.*
import android.graphics.pdf.PdfRenderer
import android.net.Uri
import android.os.*
import android.util.Base64
import android.view.*
import android.view.animation.PathInterpolator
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
                            val srcRect = args.optJSONObject("sourceRect")?.let { r ->
                                val d = HostImpl.density
                                val x = (r.optDouble("x", 0.0) * d).toFloat()
                                val y = (r.optDouble("y", 0.0) * d).toFloat()
                                val w = (r.optDouble("w", 0.0) * d).toFloat()
                                val h = (r.optDouble("h", 0.0) * d).toFloat()
                                if (w > 4f && h > 4f) RectF(x, y, x + w, y + h) else null
                            }
                            when {
                                !system && (mime=="application/pdf" || name.endsWith(".pdf",true)) -> preview(copy,true,srcRect)
                                !system && mime.startsWith("image/") -> preview(copy,false,srcRect)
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

    private fun preview(file: File,pdf: Boolean,sourceRect: RectF? = null) {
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
        var displayedZoom = 1.0
        var baseAspect = 0.0
        var zoomAnim: ValueAnimator? = null
        var dismissing = false
        val generation = AtomicInteger()
        fun applyZoom(z: Double) {
            displayedZoom = z
            if (baseAspect <= 0.0) return
            val target = (HostImpl.root.width * z).toInt().coerceAtLeast(1)
            val lp = content.layoutParams ?: return
            lp.width = target
            lp.height = (target * baseAspect).toInt().coerceAtLeast(1)
            content.layoutParams = lp
        }
        val pinchDetector = ScaleGestureDetector(a, object : ScaleGestureDetector.SimpleOnScaleGestureListener() {
            override fun onScale(detector: ScaleGestureDetector): Boolean {
                if (pdf) return false
                zoomAnim?.cancel()
                val next = (displayedZoom * detector.scaleFactor).coerceIn(1.0, 4.0)
                zoom = next
                applyZoom(next)
                return true
            }
        })
        scroll.setOnTouchListener { _, ev -> pinchDetector.onTouchEvent(ev); false }
        fun dismissSmooth() {
            if (dismissing) return
            dismissing = true
            if (Navigation.reduceMotion || !ValueAnimator.areAnimatorsEnabled() || !container.isLaidOut) {
                dialog.dismiss()
                return
            }
            val sr = sourceRect
            val anim = container.animate().setDuration(if (sr != null) 300 else 180).setInterpolator(PathInterpolator(.32f, .72f, 0f, 1f))
            if (sr != null && container.width > 0 && container.height > 0) {
                val sx = (sr.width() / container.width).coerceIn(0.15f, 1f)
                val sy = (sr.height() / container.height).coerceIn(0.15f, 1f)
                val s = maxOf(sx, sy)
                anim.scaleX(s).scaleY(s)
                    .translationX(sr.centerX() - container.width / 2f)
                    .translationY(sr.centerY() - container.height / 2f)
                    .alpha(0f)
            } else {
                anim.alpha(0f).scaleX(0.95f).scaleY(0.95f)
            }
            anim.setListener(object : AnimatorListenerAdapter() {
                override fun onAnimationEnd(animation: Animator) { dialog.dismiss() }
            }).start()
        }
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
                        baseAspect = bitmap.height.toDouble() / bitmap.width.coerceAtLeast(1)
                        displayedZoom = zoom
                        content.layoutParams = content.layoutParams.apply { width=target; height=(target.toDouble()*bitmap.height/bitmap.width).toInt() }
                        content.setImageBitmap(bitmap)
                        pageLabel.text = "${page+1} / $count"
                    }
                } catch (_: Exception) { main.post { if (generation.get()==serial) pageLabel.text="无法预览" } }
            }
        }
        fun animateZoomTo(next: Double) {
            val clamped = next.coerceIn(1.0, 4.0)
            zoom = clamped
            if (pdf) {
                render()
                return
            }
            if (Navigation.reduceMotion || !ValueAnimator.areAnimatorsEnabled() || baseAspect <= 0.0) {
                applyZoom(clamped)
                return
            }
            zoomAnim?.cancel()
            val start = displayedZoom
            zoomAnim = ValueAnimator.ofFloat(start.toFloat(), clamped.toFloat()).apply {
                duration = 200
                interpolator = PathInterpolator(.32f, .72f, 0f, 1f)
                addUpdateListener { anim -> applyZoom((anim.animatedValue as Float).toDouble()) }
                start()
            }
        }
        fun button(title: String,action: () -> Unit) {
            controls.addView(Button(a).apply { text=title; minWidth=0; minimumWidth=0; setOnClickListener { action() } })
        }
        button("关闭") { dismissSmooth() }
        if (pdf) button("‹") { if (page>0) { page--; render(); scroll.scrollTo(0,0) } }
        controls.addView(pageLabel)
        if (pdf) button("›") { if (page+1<count) { page++; render(); scroll.scrollTo(0,0) } }
        button("−") { animateZoomTo(zoom / 1.5) }
        button("+") { animateZoomTo(zoom * 1.5) }
        horizontal.addView(content)
        scroll.addView(horizontal)
        container.addView(controls,-1,-2)
        container.addView(scroll,-1,-1)
        container.observeInsets({null}) { bars,_,_ -> container.setPadding(bars.left,bars.top,bars.right,bars.bottom) }
        dialog.setContentView(container)
        dialog.setOnKeyListener { _, code, e ->
            if (code == KeyEvent.KEYCODE_BACK && e.action == KeyEvent.ACTION_UP) { dismissSmooth(); true } else false
        }
        dialog.setOnDismissListener { zoomAnim?.cancel(); generation.incrementAndGet(); content.setImageDrawable(null); io.execute { file.parentFile?.deleteRecursively() } }
        dialog.show()
        dialog.window?.edgeToEdge(false)
        if (!Navigation.reduceMotion && ValueAnimator.areAnimatorsEnabled()) {
            container.alpha = 0f
            container.post {
                val sr = sourceRect
                if (sr != null && container.width > 0 && container.height > 0) {
                    val sx = (sr.width() / container.width).coerceIn(0.15f, 1f)
                    val sy = (sr.height() / container.height).coerceIn(0.15f, 1f)
                    val s = maxOf(sx, sy)
                    container.scaleX = s
                    container.scaleY = s
                    container.translationX = sr.centerX() - container.width / 2f
                    container.translationY = sr.centerY() - container.height / 2f
                } else {
                    container.scaleX = 0.94f
                    container.scaleY = 0.94f
                }
                container.animate()
                    .alpha(1f)
                    .scaleX(1f)
                    .scaleY(1f)
                    .translationX(0f)
                    .translationY(0f)
                    .setDuration(if (sr != null) 360 else 220)
                    .setInterpolator(PathInterpolator(.32f, .72f, 0f, 1f))
                    .start()
            }
        }
        render()
    }
}
