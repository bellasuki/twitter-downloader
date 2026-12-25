package dev.mygo

import android.content.ContentValues
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.ImageFormat
import android.graphics.Matrix
import android.media.Image
import android.media.MediaCodec
import android.media.MediaCodecInfo
import android.media.MediaCodecList
import android.media.MediaExtractor
import android.media.MediaFormat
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
import java.io.RandomAccessFile
import java.util.concurrent.Executors

/**
 * XFlowAndroidPlugin bridges Android platform APIs required for Google-standard mobile behavior:
 *  - Receiving Intent.ACTION_SEND text shares from the X / Twitter Android app
 *  - Scoped Storage MediaStore insertion (Movies/XFlow, Pictures/XFlow, Download/XFlow)
 *  - Native ACTION_VIEW file opening (content:// MediaStore URI or FileProvider)
 *  - Zero-FFmpeg hardware/software MP4 frame extraction via MediaCodec + MediaMetadataRetriever
 *  - Shared WebView CookieManager, ProxyController, and attached offscreen worker WebViews
 */
class XFlowAndroidPlugin : MyGoPlugin {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val ioPool = Executors.newCachedThreadPool()
    private val decodePool = Executors.newSingleThreadExecutor()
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

    private data class DecodedFrames(
        val paths: List<String>,
        val timestampsMs: List<Long>,
        val width: Int,
        val height: Int,
        val durationMs: Long,
        val note: String = ""
    )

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

        decodePool.execute {
            try {
                val inputFile = File(inputPath)
                if (!inputFile.exists() || inputFile.length() == 0L) {
                    reply.failure(PluginFailure("InvalidInput", "source video file missing or empty"))
                    return@execute
                }
                // Belt-and-suspenders in-place MP4 repair (e.g. Twitter-vork ctts flags=0x000001 / iso5 brand)
                // so Android's Stagefright MPEG4Extractor always recognizes the video track cleanly.
                runCatching { sanitizeMp4InPlace(inputFile) }

                val outDir = File(outDirPath).apply { mkdirs() }
                val diagnostics = ArrayList<String>()

                // Tier 1: Fast linear MediaExtractor + default MediaCodec (YUV_420_888 with cropRect).
                var decoded = runCatching {
                    decodeWithMediaCodec(inputFile, outDir, fps, maxWidth, maxFrames, preferSoftware = false)
                }.onFailure { e ->
                    diagnostics.add("codec-hw:${e.javaClass.simpleName}:${e.message}")
                    cleanDirFiles(outDir)
                }.getOrNull()

                // Tier 2: Explicit Google software decoder (c2.android.* / OMX.google.*) for quirky H.264 streams.
                if (decoded == null || decoded.paths.isEmpty()) {
                    cleanDirFiles(outDir)
                    decoded = runCatching {
                        decodeWithMediaCodec(inputFile, outDir, fps, maxWidth, maxFrames, preferSoftware = true)
                    }.onFailure { e ->
                        diagnostics.add("codec-sw:${e.javaClass.simpleName}:${e.message}")
                        cleanDirFiles(outDir)
                    }.getOrNull()
                }

                // Tier 3: FD-based MediaMetadataRetriever using unscaled getFrameAtTime + API 28 getFrameAtIndex.
                if (decoded == null || decoded.paths.isEmpty()) {
                    cleanDirFiles(outDir)
                    decoded = runCatching {
                        decodeWithMetadataRetriever(inputFile, outDir, fps, maxWidth, maxFrames)
                    }.onFailure { e ->
                        diagnostics.add("retriever:${e.javaClass.simpleName}:${e.message}")
                        cleanDirFiles(outDir)
                    }.getOrNull()
                }

                if (decoded == null || decoded.paths.isEmpty()) {
                    val diagMsg = diagnostics.joinToString("; ")
                        .ifEmpty { "0 frames decoded (${inputFile.length()} bytes, head=${readHeadHex(inputFile)})" }
                    reply.failure(PluginFailure("DecodeEmpty", diagMsg))
                    return@execute
                }

                val framePaths = JSONArray()
                for (p in decoded.paths) framePaths.put(p)
                val tsArr = JSONArray()
                for (t in decoded.timestampsMs) tsArr.put(t)
                reply.success(
                    JSONObject()
                        .put("frames", framePaths)
                        .put("timestampsMs", tsArr)
                        .put("width", decoded.width)
                        .put("height", decoded.height)
                        .put("durationMs", decoded.durationMs)
                )
            } catch (e: Exception) {
                reply.failure(PluginFailure("DecodeFailed", e.message ?: e.toString()))
            }
        }
    }

    private fun readHeadHex(file: File): String {
        return runCatching {
            val buf = ByteArray(16)
            val n = FileInputStream(file).use { it.read(buf) }
            if (n <= 0) "" else buf.copyOf(n).joinToString("") { "%02x".format(it) }
        }.getOrDefault("")
    }

    private fun sanitizeMp4InPlace(file: File) {
        val totalSize = file.length()
        if (totalSize < 16L) return
        RandomAccessFile(file, "rw").use { raf ->
            val firstHdr = ByteArray(8)
            if (raf.read(firstHdr) < 8) return
            val firstType = String(firstHdr, 4, 4, Charsets.ISO_8859_1)
            if (firstType != "ftyp" && firstType != "moov" && firstType != "free" && firstType != "wide" && firstType != "mdat") {
                return
            }
            val walks = IntArray(1)
            walkAndSanitizeMp4Boxes(raf, 0L, totalSize, 0, walks)
        }
    }

    private fun readBeU32(b: ByteArray, off: Int): Long {
        return ((b[off].toLong() and 0xFFL) shl 24) or
            ((b[off + 1].toLong() and 0xFFL) shl 16) or
            ((b[off + 2].toLong() and 0xFFL) shl 8) or
            (b[off + 3].toLong() and 0xFFL)
    }

    private fun walkAndSanitizeMp4Boxes(raf: RandomAccessFile, start: Long, end: Long, depth: Int, walks: IntArray) {
        if (depth > 16 || start < 0L || end <= start) return
        val hdr = ByteArray(16)
        var pos = start
        while (pos + 8L <= end && walks[0] < 4096) {
            walks[0]++
            raf.seek(pos)
            if (raf.read(hdr, 0, 8) < 8) return
            var boxSize = readBeU32(hdr, 0)
            val boxType = String(hdr, 4, 4, Charsets.ISO_8859_1)
            var headerLen = 8L
            when (boxSize) {
                0L -> boxSize = end - pos
                1L -> {
                    if (pos + 16L > end) return
                    if (raf.read(hdr, 8, 8) < 8) return
                    val hi = readBeU32(hdr, 8)
                    val lo = readBeU32(hdr, 12)
                    val large = (hi shl 32) or lo
                    if (large < 16L || large > end - pos) return
                    boxSize = large
                    headerLen = 16L
                }
                else -> if (boxSize < 8L) return
            }
            val boxEnd = (pos + boxSize).coerceAtMost(end)
            val payloadStart = pos + headerLen
            val payloadLen = boxEnd - payloadStart

            when (boxType) {
                "ftyp" -> if (depth == 0 && payloadLen >= 8L) {
                    val readLen = payloadLen.coerceAtMost(64L).toInt()
                    val buf = ByteArray(readLen)
                    raf.seek(payloadStart)
                    if (raf.read(buf) >= 8) {
                        val major = String(buf, 0, 4, Charsets.ISO_8859_1)
                        if (major == "iso5") {
                            var hasMp4Compat = false
                            var off = 8
                            while (off + 4 <= readLen) {
                                val brand = String(buf, off, 4, Charsets.ISO_8859_1)
                                if (brand == "mp41" || brand == "mp42" || brand == "iso6" || brand == "isom" || brand == "avc1") {
                                    hasMp4Compat = true
                                    break
                                }
                                off += 4
                            }
                            if (hasMp4Compat) {
                                raf.seek(payloadStart)
                                raf.write(byteArrayOf('i'.code.toByte(), 's'.code.toByte(), 'o'.code.toByte(), 'm'.code.toByte()))
                            }
                        }
                    }
                }
                "moov", "trak", "mdia", "minf", "stbl" -> {
                    walkAndSanitizeMp4Boxes(raf, payloadStart, boxEnd, depth + 1, walks)
                }
                "ctts" -> if (payloadLen >= 8L) {
                    val vf = ByteArray(4)
                    raf.seek(payloadStart)
                    if (raf.read(vf) == 4) {
                        val ver = vf[0].toInt() and 0xFF
                        val flagsNonZero = vf[1].toInt() != 0 || vf[2].toInt() != 0 || vf[3].toInt() != 0
                        if (ver > 1 || flagsNonZero) {
                            val fixedVer = if (ver > 1) 0 else ver
                            raf.seek(payloadStart)
                            raf.write(byteArrayOf(fixedVer.toByte(), 0, 0, 0))
                        }
                    }
                }
                "stts", "stss", "stsc", "stsz", "stz2", "stco", "co64" -> if (payloadLen >= 8L) {
                    val vf = ByteArray(4)
                    raf.seek(payloadStart)
                    if (raf.read(vf) == 4) {
                        if (vf[0].toInt() != 0 || vf[1].toInt() != 0 || vf[2].toInt() != 0 || vf[3].toInt() != 0) {
                            raf.seek(payloadStart)
                            raf.write(byteArrayOf(0, 0, 0, 0))
                        }
                    }
                }
            }
            if (boxEnd <= pos) return
            pos = boxEnd
        }
    }

    private fun cleanDirFiles(dir: File) {
        dir.listFiles()?.forEach { runCatching { it.delete() } }
    }

    private fun findSoftwareDecoderName(mime: String): String? {
        val list = MediaCodecList(MediaCodecList.ALL_CODECS)
        var fallback: String? = null
        for (info in list.codecInfos) {
            if (info.isEncoder) continue
            if (!info.supportedTypes.any { it.equals(mime, ignoreCase = true) }) continue
            val name = info.name
            if (name.startsWith("c2.android.", ignoreCase = true)) return name
            if (name.startsWith("OMX.google.", ignoreCase = true) && fallback == null) fallback = name
        }
        return fallback
    }

    private fun decodeWithMediaCodec(
        inputFile: File,
        outDir: File,
        fps: Int,
        maxWidth: Int,
        maxFrames: Int,
        preferSoftware: Boolean
    ): DecodedFrames {
        val extractor = MediaExtractor()
        var codec: MediaCodec? = null
        var fis: FileInputStream? = null
        try {
            fis = FileInputStream(inputFile)
            extractor.setDataSource(fis.fd, 0L, inputFile.length())

            var trackIdx = -1
            var trackFormat: MediaFormat? = null
            var mime = ""
            val seenMimes = ArrayList<String>()
            for (i in 0 until extractor.trackCount) {
                val fmt = extractor.getTrackFormat(i)
                val m = fmt.getString(MediaFormat.KEY_MIME) ?: ""
                seenMimes.add(m)
                if (m.startsWith("video/") && trackIdx < 0) {
                    trackIdx = i
                    trackFormat = fmt
                    mime = m
                }
            }
            if (trackIdx < 0 || trackFormat == null) {
                throw IllegalStateException(
                    "no video track found (tracks=${extractor.trackCount}, mimes=$seenMimes, bytes=${inputFile.length()}, head=${readHeadHex(inputFile)})"
                )
            }
            extractor.selectTrack(trackIdx)

            val rotation = if (trackFormat.containsKey(MediaFormat.KEY_ROTATION)) {
                trackFormat.getInteger(MediaFormat.KEY_ROTATION)
            } else {
                0
            }
            val durationMs = if (trackFormat.containsKey(MediaFormat.KEY_DURATION)) {
                trackFormat.getLong(MediaFormat.KEY_DURATION) / 1000L
            } else {
                0L
            }

            trackFormat.setInteger(
                MediaFormat.KEY_COLOR_FORMAT,
                MediaCodecInfo.CodecCapabilities.COLOR_FormatYUV420Flexible
            )

            codec = if (preferSoftware) {
                val swName = findSoftwareDecoderName(mime)
                    ?: throw IllegalStateException("no software decoder for $mime")
                MediaCodec.createByCodecName(swName)
            } else {
                MediaCodec.createDecoderByType(mime)
            }
            codec.configure(trackFormat, null, null, 0)
            codec.start()

            val stepUs = (1_000_000L / fps.toLong()).coerceAtLeast(33_333L)
            val info = MediaCodec.BufferInfo()
            val savedPaths = ArrayList<String>()
            val savedTsMs = ArrayList<Long>()
            var lastSavedPtsUs = Long.MIN_VALUE
            var outW = 0
            var outH = 0
            var inputDone = false
            var outputDone = false
            var idleLoops = 0
            var outBuffers = 0

            while (!outputDone && savedPaths.size < maxFrames && idleLoops < 300) {
                var progressed = false

                if (!inputDone) {
                    val inIdx = codec.dequeueInputBuffer(10_000L)
                    if (inIdx >= 0) {
                        progressed = true
                        val inBuf = codec.getInputBuffer(inIdx)
                        val sampleSize = if (inBuf != null) extractor.readSampleData(inBuf, 0) else -1
                        if (sampleSize < 0) {
                            codec.queueInputBuffer(inIdx, 0, 0, 0L, MediaCodec.BUFFER_FLAG_END_OF_STREAM)
                            inputDone = true
                        } else {
                            val ptsUs = extractor.sampleTime.coerceAtLeast(0L)
                            val flags = if ((extractor.sampleFlags and MediaExtractor.SAMPLE_FLAG_SYNC) != 0) {
                                MediaCodec.BUFFER_FLAG_KEY_FRAME
                            } else {
                                0
                            }
                            codec.queueInputBuffer(inIdx, 0, sampleSize, ptsUs, flags)
                            extractor.advance()
                        }
                    }
                }

                val outIdx = codec.dequeueOutputBuffer(info, 10_000L)
                if (outIdx >= 0) {
                    progressed = true
                    val isEos = (info.flags and MediaCodec.BUFFER_FLAG_END_OF_STREAM) != 0
                    val isConfig = (info.flags and MediaCodec.BUFFER_FLAG_CODEC_CONFIG) != 0
                    try {
                        if (!isConfig && info.size > 0 && savedPaths.size < maxFrames) {
                            outBuffers++
                            val pts = info.presentationTimeUs.coerceAtLeast(0L)
                            if (lastSavedPtsUs == Long.MIN_VALUE || pts <= lastSavedPtsUs || pts - lastSavedPtsUs >= stepUs - 5_000L) {
                                val image = codec.getOutputImage(outIdx)
                                if (image != null) {
                                    try {
                                        val rawBmp = yuvImageToBitmap(image)
                                        val finalBmp = transformAndScaleBitmap(rawBmp, rotation, maxWidth)
                                        val outFile = File(outDir, String.format("f_%04d.png", savedPaths.size))
                                        FileOutputStream(outFile).use { fos ->
                                            finalBmp.compress(Bitmap.CompressFormat.PNG, 100, fos)
                                        }
                                        outW = finalBmp.width
                                        outH = finalBmp.height
                                        finalBmp.recycle()
                                        savedPaths.add(outFile.absolutePath)
                                        savedTsMs.add(pts / 1000L)
                                        lastSavedPtsUs = pts
                                    } finally {
                                        image.close()
                                    }
                                }
                            }
                        }
                    } finally {
                        codec.releaseOutputBuffer(outIdx, false)
                    }
                    if (isEos) outputDone = true
                } else if (outIdx == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
                    progressed = true
                }

                if (progressed) {
                    idleLoops = 0
                } else {
                    idleLoops++
                }
            }

            if (savedPaths.isEmpty()) {
                throw IllegalStateException("0 images decoded (outBufs=$outBuffers, mime=$mime)")
            }
            return DecodedFrames(savedPaths, savedTsMs, outW, outH, durationMs)
        } finally {
            runCatching { codec?.stop() }
            runCatching { codec?.release() }
            runCatching { extractor.release() }
            runCatching { fis?.close() }
        }
    }

    private fun decodeWithMetadataRetriever(
        inputFile: File,
        outDir: File,
        fps: Int,
        maxWidth: Int,
        maxFrames: Int
    ): DecodedFrames {
        val retriever = MediaMetadataRetriever()
        var fis: FileInputStream? = null
        try {
            fis = FileInputStream(inputFile)
            retriever.setDataSource(fis.fd, 0L, inputFile.length())

            val durationMs = retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_DURATION)?.toLongOrNull() ?: 0L
            val effDurMs = if (durationMs > 0L) durationMs else 6000L
            val stepUs = (1_000_000L / fps.toLong()).coerceAtLeast(33_333L)
            val maxTimeUs = effDurMs * 1000L
            val savedPaths = ArrayList<String>()
            val savedTsMs = ArrayList<Long>()
            var outW = 0
            var outH = 0

            var tUs = 0L
            while (tUs < maxTimeUs && savedPaths.size < maxFrames) {
                val raw = retriever.getFrameAtTime(tUs, MediaMetadataRetriever.OPTION_CLOSEST)
                    ?: retriever.getFrameAtTime(tUs, MediaMetadataRetriever.OPTION_CLOSEST_SYNC)
                    ?: if (savedPaths.isEmpty()) retriever.getFrameAtTime(-1L) else null
                if (raw != null) {
                    val finalBmp = transformAndScaleBitmap(raw, 0, maxWidth)
                    val outFile = File(outDir, String.format("f_%04d.png", savedPaths.size))
                    FileOutputStream(outFile).use { fos ->
                        finalBmp.compress(Bitmap.CompressFormat.PNG, 100, fos)
                    }
                    outW = finalBmp.width
                    outH = finalBmp.height
                    finalBmp.recycle()
                    savedPaths.add(outFile.absolutePath)
                    savedTsMs.add(tUs / 1000L)
                } else if (savedPaths.isNotEmpty() && tUs > 1_000_000L) {
                    break
                }
                tUs += stepUs
            }

            // API 28+ sequential frame index fallback when timestamp seeks return null.
            if (savedPaths.isEmpty() && Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
                val totalFrames = retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_FRAME_COUNT)?.toIntOrNull() ?: 60
                val limit = totalFrames.coerceIn(1, maxFrames)
                for (i in 0 until limit) {
                    val raw = runCatching { retriever.getFrameAtIndex(i) }.getOrNull() ?: break
                    val finalBmp = transformAndScaleBitmap(raw, 0, maxWidth)
                    val outFile = File(outDir, String.format("f_%04d.png", savedPaths.size))
                    FileOutputStream(outFile).use { fos ->
                        finalBmp.compress(Bitmap.CompressFormat.PNG, 100, fos)
                    }
                    outW = finalBmp.width
                    outH = finalBmp.height
                    finalBmp.recycle()
                    savedPaths.add(outFile.absolutePath)
                    savedTsMs.add((i.toLong() * effDurMs) / limit.toLong())
                }
            }

            return DecodedFrames(savedPaths, savedTsMs, outW, outH, durationMs)
        } finally {
            runCatching { retriever.release() }
            runCatching { fis?.close() }
        }
    }

    private fun yuvImageToBitmap(image: Image): Bitmap {
        val crop = image.cropRect
        val hasCrop = crop.width() > 0 && crop.height() > 0
        val left = if (hasCrop) crop.left else 0
        val top = if (hasCrop) crop.top else 0
        val width = (if (hasCrop) crop.width() else image.width).coerceAtLeast(1)
        val height = (if (hasCrop) crop.height() else image.height).coerceAtLeast(1)
        if (image.format != ImageFormat.YUV_420_888 || image.planes.size < 3) {
            throw IllegalStateException("unsupported image format ${image.format}")
        }
        val yPlane = image.planes[0]
        val uPlane = image.planes[1]
        val vPlane = image.planes[2]

        val yBuf = yPlane.buffer
        val uBuf = uPlane.buffer
        val vBuf = vPlane.buffer

        val yRowStride = yPlane.rowStride
        val yPixelStride = yPlane.pixelStride
        val uRowStride = uPlane.rowStride
        val uPixelStride = uPlane.pixelStride
        val vRowStride = vPlane.rowStride
        val vPixelStride = vPlane.pixelStride

        val yCap = yBuf.limit()
        val uCap = uBuf.limit()
        val vCap = vBuf.limit()
        val argb = IntArray(width * height)

        var outPos = 0
        for (row in 0 until height) {
            val srcRow = top + row
            val uvRow = srcRow shr 1
            val yRowOffset = srcRow * yRowStride
            val uRowOffset = uvRow * uRowStride
            val vRowOffset = uvRow * vRowStride
            for (col in 0 until width) {
                val srcCol = left + col
                val uvCol = srcCol shr 1
                val yIdx = yRowOffset + srcCol * yPixelStride
                val uIdx = uRowOffset + uvCol * uPixelStride
                val vIdx = vRowOffset + uvCol * vPixelStride

                val yVal = if (yIdx in 0 until yCap) (yBuf.get(yIdx).toInt() and 0xFF) else 0
                val uVal = if (uIdx in 0 until uCap) (uBuf.get(uIdx).toInt() and 0xFF) - 128 else 0
                val vVal = if (vIdx in 0 until vCap) (vBuf.get(vIdx).toInt() and 0xFF) - 128 else 0

                val c = (yVal - 16).coerceAtLeast(0)
                var r = (298 * c + 409 * vVal + 128) shr 8
                var g = (298 * c - 100 * uVal - 208 * vVal + 128) shr 8
                var b = (298 * c + 516 * uVal + 128) shr 8
                if (r < 0) r = 0 else if (r > 255) r = 255
                if (g < 0) g = 0 else if (g > 255) g = 255
                if (b < 0) b = 0 else if (b > 255) b = 255

                argb[outPos++] = (0xFF shl 24) or (r shl 16) or (g shl 8) or b
            }
        }
        return Bitmap.createBitmap(argb, width, height, Bitmap.Config.ARGB_8888)
    }

    private fun transformAndScaleBitmap(raw: Bitmap, rotation: Int, maxWidth: Int): Bitmap {
        var cur = raw
        if (rotation != 0) {
            val m = Matrix().apply { postRotate(rotation.toFloat()) }
            val rotated = Bitmap.createBitmap(cur, 0, 0, cur.width, cur.height, m, true)
            if (rotated !== cur) cur.recycle()
            cur = rotated
        }
        if (cur.width > maxWidth && maxWidth > 0) {
            val dstW = maxWidth
            val dstH = ((cur.height.toLong() * dstW.toLong()) / cur.width.toLong()).toInt().coerceAtLeast(2)
            val scaled = Bitmap.createScaledBitmap(cur, dstW, dstH, true)
            if (scaled !== cur) cur.recycle()
            cur = scaled
        }
        return cur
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
