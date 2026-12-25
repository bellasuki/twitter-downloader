package dev.mygo

import android.content.ContentValues
import android.content.Intent
import android.graphics.Bitmap
import android.media.MediaMetadataRetriever
import android.media.MediaScannerConnection
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.provider.MediaStore
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.MimeTypeMap
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebStorage
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import androidx.core.content.FileProvider
import androidx.webkit.ProxyConfig
import androidx.webkit.ProxyController
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import org.json.JSONArray
import org.json.JSONObject
import org.json.JSONTokener
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.util.concurrent.Executors

/**
 * XFlowAndroidPlugin bridges Android platform APIs required for Google-standard mobile behavior:
 *  - Receiving Intent.ACTION_SEND text shares from the X / Twitter Android app
 *  - Scoped Storage MediaStore insertion (Movies/XFlow, Pictures/XFlow, Download/XFlow)
 *  - Native ACTION_VIEW file opening (content:// MediaStore URI or FileProvider)
 *  - Zero-FFmpeg hardware-accelerated MP4 frame extraction via MediaMetadataRetriever
 *  - Shared WebView CookieManager, ProxyController, and attached offscreen worker WebViews
 */
class XFlowAndroidPlugin : MyGoPlugin {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val ioPool = Executors.newCachedThreadPool()
    private val workers = HashMap<String, WebView>()
    private val workerPreload = HashMap<String, String>()

    @Volatile
    private var pendingShare: String = ""

    @Volatile
    private var lastShareText: String = ""

    @Volatile
    private var lastShareAtMs: Long = 0L

    init {
        val prevIntent = PluginHost.onIntent
        PluginHost.onIntent = { intent ->
            prevIntent?.invoke(intent)
            handleIncomingIntent(intent)
        }
    }

    private fun handleIncomingIntent(intent: Intent) {
        val action = intent.action ?: return
        var extracted = ""
        if (action == Intent.ACTION_SEND && (intent.type == null || intent.type?.startsWith("text/") == true)) {
            val txt = intent.getStringExtra(Intent.EXTRA_TEXT)?.trim().orEmpty()
            val subj = intent.getStringExtra(Intent.EXTRA_SUBJECT)?.trim().orEmpty()
            extracted = when {
                txt.isNotEmpty() -> txt
                subj.isNotEmpty() -> subj
                else -> ""
            }
        }
        if (extracted.isEmpty()) return

        val now = System.currentTimeMillis()
        if (extracted == lastShareText && now - lastShareAtMs < 1500L) {
            return
        }
        lastShareText = extracted
        lastShareAtMs = now
        pendingShare = extracted
        PluginHost.emit("xflow_android", "shared_text", extracted)
    }

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        when (method) {
            "consumePendingShare" -> {
                val out = pendingShare
                pendingShare = ""
                reply.success(JSONObject().put("text", out))
            }

            "saveToGallery" -> handleSaveToGallery(args, reply)
            "openMedia" -> handleOpenMedia(args, reply)
            "extractFrames" -> handleExtractFrames(args, reply)
            "hasXCookies" -> handleHasXCookies(reply)
            "setXCookies" -> handleSetXCookies(args, reply)
            "clearXCookies" -> handleClearXCookies(reply)
            "setWebViewProxy" -> handleSetWebViewProxy(args, reply)
            "workerLoad" -> handleWorkerLoad(args, reply)
            "workerEval" -> handleWorkerEval(args, reply)
            "workerURL" -> handleWorkerURL(args, reply)
            "workerDestroy" -> handleWorkerDestroy(args, reply)
            else -> reply.failure(PluginFailure("NoMethod", "unknown xflow_android method: $method"))
        }
    }

    private fun handleSaveToGallery(args: JSONObject, reply: PluginReply) {
        val srcPath = args.optString("path").trim()
        val mediaType = args.optString("mediaType").trim().lowercase()
        val requestedName = args.optString("filename").trim()
        if (srcPath.isEmpty()) {
            reply.failure(PluginFailure("InvalidArgs", "missing path"))
            return
        }

        ioPool.execute {
            try {
                val srcFile = File(srcPath)
                if (!srcFile.exists() || !srcFile.isFile) {
                    reply.failure(PluginFailure("NotFound", "file not found: $srcPath"))
                    return@execute
                }
                val displayName = if (requestedName.isNotEmpty()) requestedName else srcFile.name
                val ext = srcFile.extension.lowercase()
                val mime = detectMimeType(ext, mediaType)
                val ctx = PluginHost.context

                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                    val (collection, relDir) = when {
                        mime.startsWith("video/") -> Pair(
                            MediaStore.Video.Media.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY),
                            Environment.DIRECTORY_MOVIES + "/XFlow"
                        )
                        mime.startsWith("image/") -> Pair(
                            MediaStore.Images.Media.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY),
                            Environment.DIRECTORY_PICTURES + "/XFlow"
                        )
                        else -> Pair(
                            MediaStore.Downloads.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY),
                            Environment.DIRECTORY_DOWNLOADS + "/XFlow"
                        )
                    }

                    val values = ContentValues().apply {
                        put(MediaStore.MediaColumns.DISPLAY_NAME, displayName)
                        put(MediaStore.MediaColumns.MIME_TYPE, mime)
                        put(MediaStore.MediaColumns.RELATIVE_PATH, relDir)
                        put(MediaStore.MediaColumns.IS_PENDING, 1)
                    }

                    val resolver = ctx.contentResolver
                    val uri = resolver.insert(collection, values)
                        ?: throw IllegalStateException("MediaStore insert returned null")

                    try {
                        resolver.openOutputStream(uri)?.use { out ->
                            FileInputStream(srcFile).use { input ->
                                input.copyTo(out, 64 * 1024)
                            }
                        } ?: throw IllegalStateException("Failed to open MediaStore output stream")

                        val doneValues = ContentValues().apply {
                            put(MediaStore.MediaColumns.IS_PENDING, 0)
                        }
                        resolver.update(uri, doneValues, null, null)
                    } catch (e: Exception) {
                        runCatching { resolver.delete(uri, null, null) }
                        throw e
                    }

                    reply.success(
                        JSONObject()
                            .put("uri", uri.toString())
                            .put("displayPath", "$relDir/$displayName")
                            .put("savedToGallery", true)
                    )
                } else {
                    // Android 8.0–9 (API 26–28): notify media scanner on the local downloaded file.
                    MediaScannerConnection.scanFile(ctx, arrayOf(srcFile.absolutePath), arrayOf(mime), null)
                    reply.success(
                        JSONObject()
                            .put("uri", "")
                            .put("displayPath", srcFile.absolutePath)
                            .put("savedToGallery", false)
                    )
                }
            } catch (e: Exception) {
                reply.failure(PluginFailure("MediaStoreError", e.message ?: e.toString()))
            }
        }
    }

    private fun handleOpenMedia(args: JSONObject, reply: PluginReply) {
        val rawUri = args.optString("uri").trim()
        val path = args.optString("path").trim()
        val explicitMime = args.optString("mimeType").trim()

        val ctx = PluginHost.context
        val activity = PluginHost.activity
        try {
            val targetUri: Uri
            val mime: String
            if (rawUri.startsWith("content://")) {
                targetUri = Uri.parse(rawUri)
                mime = explicitMime.ifEmpty { ctx.contentResolver.getType(targetUri) ?: "*/*" }
            } else {
                val f = File(path)
                if (!f.exists()) {
                    reply.failure(PluginFailure("NotFound", "file does not exist"))
                    return
                }
                targetUri = FileProvider.getUriForFile(ctx, ctx.packageName + ".mygo.files", f)
                mime = explicitMime.ifEmpty { detectMimeType(f.extension.lowercase(), "") }
            }

            val viewIntent = Intent(Intent.ACTION_VIEW).apply {
                setDataAndType(targetUri, mime)
                addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                if (activity == null) addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            val starter = activity ?: ctx
            try {
                starter.startActivity(viewIntent)
            } catch (_: Exception) {
                val chooser = Intent.createChooser(viewIntent, null)
                if (activity == null) chooser.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                starter.startActivity(chooser)
            }
            reply.success(JSONObject().put("ok", true))
        } catch (e: Exception) {
            reply.failure(PluginFailure("OpenFailed", e.message ?: e.toString()))
        }
    }

    private fun handleExtractFrames(args: JSONObject, reply: PluginReply) {
        val inputPath = args.optString("inputPath").trim()
        val outDirPath = args.optString("outDir").trim()
        val fps = args.optInt("fps", 15).coerceIn(5, 30)
        val maxWidth = args.optInt("maxWidth", 480).coerceIn(120, 1080)
        val maxFrames = args.optInt("maxFrames", 240).coerceIn(1, 300)

        if (inputPath.isEmpty() || outDirPath.isEmpty()) {
            reply.failure(PluginFailure("InvalidArgs", "inputPath and outDir are required"))
            return
        }

        ioPool.execute {
            val retriever = MediaMetadataRetriever()
            try {
                val outDir = File(outDirPath).apply { mkdirs() }
                retriever.setDataSource(inputPath)

                val durationMs = retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_DURATION)?.toLongOrNull() ?: 0L
                var srcW = retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_WIDTH)?.toIntOrNull() ?: 0
                var srcH = retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_HEIGHT)?.toIntOrNull() ?: 0
                val rot = retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_ROTATION)?.toIntOrNull() ?: 0
                if (rot == 90 || rot == 270) {
                    val tmp = srcW
                    srcW = srcH
                    srcH = tmp
                }

                var dstW = srcW
                var dstH = srcH
                if (dstW <= 0 || dstH <= 0) {
                    dstW = maxWidth
                    dstH = maxWidth
                } else if (dstW > maxWidth) {
                    dstH = ((dstH.toLong() * maxWidth.toLong()) / dstW.toLong()).toInt().coerceAtLeast(2)
                    dstW = maxWidth
                }
                if (dstW % 2 != 0) dstW = (dstW - 1).coerceAtLeast(2)
                if (dstH % 2 != 0) dstH = (dstH - 1).coerceAtLeast(2)

                val effDurMs = if (durationMs > 0L) durationMs else 6000L
                val stepUs = (1_000_000L / fps.toLong()).coerceAtLeast(33_333L)
                val maxTimeUs = effDurMs * 1000L
                val framePaths = JSONArray()

                var idx = 0
                var tUs = 0L
                while (tUs < maxTimeUs && idx < maxFrames) {
                    val bmp: Bitmap? = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O_MR1) {
                        retriever.getScaledFrameAtTime(tUs, MediaMetadataRetriever.OPTION_CLOSEST, dstW, dstH)
                            ?: retriever.getScaledFrameAtTime(tUs, MediaMetadataRetriever.OPTION_CLOSEST_SYNC, dstW, dstH)
                    } else {
                        val raw = retriever.getFrameAtTime(tUs, MediaMetadataRetriever.OPTION_CLOSEST)
                            ?: retriever.getFrameAtTime(tUs, MediaMetadataRetriever.OPTION_CLOSEST_SYNC)
                        if (raw != null && (raw.width > dstW || raw.height > dstH)) {
                            val scaled = Bitmap.createScaledBitmap(raw, dstW, dstH, true)
                            if (scaled !== raw) raw.recycle()
                            scaled
                        } else {
                            raw
                        }
                    }

                    if (bmp != null) {
                        val outFile = File(outDir, String.format("f_%04d.png", idx))
                        FileOutputStream(outFile).use { fos ->
                            bmp.compress(Bitmap.CompressFormat.PNG, 100, fos)
                        }
                        dstW = bmp.width
                        dstH = bmp.height
                        bmp.recycle()
                        framePaths.put(outFile.absolutePath)
                        idx++
                    } else if (idx > 0 && tUs > 1_000_000L) {
                        break
                    }
                    tUs += stepUs
                }

                reply.success(
                    JSONObject()
                        .put("frames", framePaths)
                        .put("width", dstW)
                        .put("height", dstH)
                        .put("durationMs", durationMs)
                )
            } catch (e: Exception) {
                reply.failure(PluginFailure("DecodeFailed", e.message ?: e.toString()))
            } finally {
                runCatching { retriever.release() }
            }
        }
    }

    private fun handleHasXCookies(reply: PluginReply) {
        try {
            val cm = CookieManager.getInstance()
            val rawX = cm.getCookie("https://x.com").orEmpty()
            val rawTw = cm.getCookie("https://twitter.com").orEmpty()
            val combined = "$rawX; $rawTw"
            var hasAuth = false
            var hasCt0 = false
            for (part in combined.split(';')) {
                val kv = part.trim()
                val eq = kv.indexOf('=')
                if (eq <= 0) continue
                val k = kv.substring(0, eq).trim()
                val v = kv.substring(eq + 1).trim()
                if (k == "auth_token" && v.isNotEmpty()) hasAuth = true
                if (k == "ct0" && v.isNotEmpty()) hasCt0 = true
            }
            reply.success(JSONObject().put("loggedIn", hasAuth && hasCt0))
        } catch (e: Exception) {
            reply.failure(PluginFailure("CookieError", e.message ?: e.toString()))
        }
    }

    private fun handleSetXCookies(args: JSONObject, reply: PluginReply) {
        val authToken = args.optString("authToken").trim()
        val ct0 = args.optString("ct0").trim()
        if (authToken.isEmpty() || ct0.isEmpty()) {
            reply.failure(PluginFailure("InvalidArgs", "authToken and ct0 are required"))
            return
        }
        try {
            val cm = CookieManager.getInstance()
            cm.setAcceptCookie(true)
            for ((origin, domain) in listOf(Pair("https://x.com", ".x.com"), Pair("https://twitter.com", ".twitter.com"))) {
                cm.setCookie(origin, "auth_token=$authToken; Domain=$domain; Path=/; Secure; HttpOnly; SameSite=None; Max-Age=31536000")
                cm.setCookie(origin, "ct0=$ct0; Domain=$domain; Path=/; Secure; SameSite=Lax; Max-Age=31536000")
            }
            cm.flush()
            reply.success(JSONObject().put("loggedIn", true))
        } catch (e: Exception) {
            reply.failure(PluginFailure("CookieError", e.message ?: e.toString()))
        }
    }

    private fun handleClearXCookies(reply: PluginReply) {
        try {
            val cm = CookieManager.getInstance()
            cm.removeAllCookies {
                cm.flush()
                runCatching { WebStorage.getInstance().deleteAllData() }
                reply.success(JSONObject().put("ok", true))
            }
        } catch (e: Exception) {
            reply.failure(PluginFailure("CookieError", e.message ?: e.toString()))
        }
    }

    private fun handleSetWebViewProxy(args: JSONObject, reply: PluginReply) {
        val proxyURL = args.optString("proxyUrl").trim()
        if (!WebViewFeature.isFeatureSupported(WebViewFeature.PROXY_OVERRIDE)) {
            reply.success(JSONObject().put("applied", false))
            return
        }
        try {
            val ctl = ProxyController.getInstance()
            val exec = java.util.concurrent.Executor { r -> mainHandler.post(r) }
            if (proxyURL.isEmpty()) {
                ctl.clearProxyOverride(exec) {
                    reply.success(JSONObject().put("applied", true))
                }
            } else {
                val cfg = ProxyConfig.Builder()
                    .addProxyRule(proxyURL)
                    .addBypassRule("localhost")
                    .addBypassRule("127.0.0.1")
                    .build()
                ctl.setProxyOverride(cfg, exec) {
                    reply.success(JSONObject().put("applied", true))
                }
            }
        } catch (e: Exception) {
            reply.failure(PluginFailure("ProxyError", e.message ?: e.toString()))
        }
    }

    private fun ensureWorker(slot: String, preloadJS: String): WebView {
        val existing = workers[slot]
        if (existing != null) {
            return existing
        }
        val ctx = HostImpl.activity ?: PluginHost.context
        val wv = WebView(ctx).apply {
            alpha = 0.01f
            translationX = -10000f
            isClickable = false
            isFocusable = false
            isFocusableInTouchMode = false
        }
        val settings = wv.settings
        settings.javaScriptEnabled = true
        settings.domStorageEnabled = true
        settings.databaseEnabled = true
        settings.mediaPlaybackRequiresUserGesture = true
        settings.mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
        // Remove the "; wv" token so X serves its full GraphQL web app cleanly.
        val cleanUA = settings.userAgentString.replace("; wv)", ")")
        settings.userAgentString = cleanUA

        val cm = CookieManager.getInstance()
        cm.setAcceptCookie(true)
        cm.setAcceptThirdPartyCookies(wv, true)

        if (preloadJS.isNotEmpty()) {
            workerPreload[slot] = preloadJS
            if (WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)) {
                WebViewCompat.addDocumentStartJavaScript(wv, preloadJS, setOf("*"))
            }
        }

        wv.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                val scheme = request.url.scheme?.lowercase()
                return scheme != "http" && scheme != "https" && scheme != "about"
            }

            override fun onPageStarted(view: WebView, url: String?, favicon: Bitmap?) {
                val js = workerPreload[slot]
                if (!js.isNullOrEmpty() && !WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)) {
                    view.evaluateJavascript(js, null)
                }
            }
        }

        // Attach behind MyGo's opaque surface at index 0 with desktop-like viewport bounds so
        // X's IntersectionObserver and virtualized media grid fire reliably during pagination.
        val lp = FrameLayout.LayoutParams(1080, 1920)
        HostImpl.root.addView(wv, 0, lp)
        workers[slot] = wv
        return wv
    }

    private fun handleWorkerLoad(args: JSONObject, reply: PluginReply) {
        val slot = args.optString("slot", "account")
        val targetURL = args.optString("url").trim()
        val preloadJS = args.optString("preloadJS")
        if (targetURL.isEmpty()) {
            reply.failure(PluginFailure("InvalidArgs", "url is required"))
            return
        }
        try {
            val wv = ensureWorker(slot, preloadJS)
            wv.loadUrl(targetURL)
            reply.success(JSONObject().put("ok", true))
        } catch (e: Exception) {
            reply.failure(PluginFailure("WorkerError", e.message ?: e.toString()))
        }
    }

    private fun handleWorkerEval(args: JSONObject, reply: PluginReply) {
        val slot = args.optString("slot", "account")
        val js = args.optString("js")
        val wv = workers[slot]
        if (wv == null) {
            reply.success(JSONObject().put("value", ""))
            return
        }
        try {
            wv.evaluateJavascript(js) { raw ->
                val decoded = decodeJSResult(raw)
                reply.success(JSONObject().put("value", decoded))
            }
        } catch (e: Exception) {
            reply.failure(PluginFailure("EvalError", e.message ?: e.toString()))
        }
    }

    private fun handleWorkerURL(args: JSONObject, reply: PluginReply) {
        val slot = args.optString("slot", "account")
        val wv = workers[slot]
        reply.success(JSONObject().put("url", wv?.url.orEmpty()))
    }

    private fun handleWorkerDestroy(args: JSONObject, reply: PluginReply) {
        val slot = args.optString("slot", "account")
        val wv = workers.remove(slot)
        workerPreload.remove(slot)
        if (wv != null) {
            runCatching {
                wv.stopLoading()
                (wv.parent as? ViewGroup)?.removeView(wv)
                wv.destroy()
            }
        }
        reply.success(JSONObject().put("ok", true))
    }

    private fun decodeJSResult(raw: String?): String {
        if (raw == null || raw == "null" || raw == "undefined") return ""
        return try {
            when (val parsed = JSONTokener(raw).nextValue()) {
                is String -> parsed
                JSONObject.NULL, null -> ""
                else -> parsed.toString()
            }
        } catch (_: Exception) {
            raw
        }
    }

    private fun detectMimeType(ext: String, mediaType: String): String {
        return when (ext) {
            "mp4", "m4v" -> "video/mp4"
            "webm" -> "video/webm"
            "gif" -> "image/gif"
            "png" -> "image/png"
            "webp" -> "image/webp"
            "jpg", "jpeg" -> "image/jpeg"
            else -> {
                MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext)
                    ?: when (mediaType) {
                        "video" -> "video/mp4"
                        "gif" -> "image/gif"
                        "photo" -> "image/jpeg"
                        else -> "application/octet-stream"
                    }
            }
        }
    }
}
