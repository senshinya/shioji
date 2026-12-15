package dev.mygo

import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import androidx.core.content.FileProvider
import org.json.JSONObject
import java.io.File
import java.util.concurrent.Executors

internal object ShiojiAppUpdate {
    private val io = Executors.newSingleThreadExecutor()
    private val main = Handler(Looper.getMainLooper())
    private val ctx get() = PluginHost.context
    private val apk get() = File(ctx.cacheDir, "shioji-update.apk")

    // Package replacement ends this process before an installer result can arrive.
    // Only discard files from a previous install or an interrupted download.
    @Suppress("DEPRECATION")
    fun cleanOnLaunch() {
        io.execute {
            File(apk.path + ".part").delete()
            if (apk.isFile && apk.lastModified() <= ctx.packageManager.getPackageInfo(ctx.packageName, 0).lastUpdateTime) {
                apk.delete()
            }
        }
    }

    @Suppress("DEPRECATION")
    fun call(method: String, args: JSONObject, reply: PluginReply) {
        io.execute {
            try {
                val pm = ctx.packageManager
                val installed = pm.getPackageInfo(ctx.packageName, PackageManager.GET_SIGNING_CERTIFICATES)
                if (method == "appUpdateInfo") {
                    reply.success(mapOf("code" to installed.longVersionCode, "path" to apk.absolutePath))
                    return@execute
                }
                val next = pm.getPackageArchiveInfo(apk.absolutePath, PackageManager.GET_SIGNING_CERTIFICATES)
                val signer = installed.signingInfo?.apkContentsSigners?.singleOrNull()
                val error = when {
                    next == null -> "无法读取安装包，请重新下载"
                    next.packageName != installed.packageName -> "安装包与当前应用不匹配"
                    next.longVersionCode <= installed.longVersionCode ||
                        next.longVersionCode != args.getLong("code") ||
                        next.versionName != args.getString("version") -> "安装包版本不匹配，请重新检查更新"
                    signer == null || next.signingInfo?.apkContentsSigners?.singleOrNull() != signer ->
                        "签名不一致，无法覆盖安装。调试版和正式版不能互相更新"
                    next.applicationInfo?.minSdkVersion?.let { it > Build.VERSION.SDK_INT } == true ->
                        "当前 Android 版本不支持此更新"
                    else -> null
                }
                if (error != null) {
                    apk.delete()
                    reply.failure(PluginFailure("InvalidUpdate", error))
                } else if (method == "verifyAppUpdate") {
                    reply.success(null)
                } else {
                    main.post { install(args, reply) }
                }
            } catch (_: Exception) {
                reply.failure(PluginFailure("InvalidUpdate", "无法核验安装包，请重新检查更新"))
            }
        }
    }

    // A download never opens another activity. Request access only after an
    // explicit install tap, then reverify the APK when returning from Settings.
    private fun install(args: JSONObject, reply: PluginReply) {
        val host = PluginHost.activity
        if (host == null || host.isFinishing || host.isDestroyed) {
            return reply.failure(PluginFailure("Install", "请返回应用后重试"))
        }
        try {
            if (!host.packageManager.canRequestPackageInstalls()) {
                val settings = Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:" + host.packageName))
                PluginHost.startForResult(settings) { _, _ ->
                    if (ctx.packageManager.canRequestPackageInstalls()) {
                        call("installAppUpdate", args, reply)
                    } else {
                        reply.failure(PluginFailure("Install", "尚未允许 Shioji 安装应用，点按可重试"))
                    }
                }
                return
            }
            val uri = FileProvider.getUriForFile(host, host.packageName + ".mygo.files", apk)
            val intent = Intent(Intent.ACTION_VIEW)
                .setDataAndType(uri, "application/vnd.android.package-archive")
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            host.startActivity(intent)
            reply.success(null)
        } catch (_: Exception) {
            reply.failure(PluginFailure("Install", "无法打开系统安装界面，请检查设备的安装限制"))
        }
    }
}
