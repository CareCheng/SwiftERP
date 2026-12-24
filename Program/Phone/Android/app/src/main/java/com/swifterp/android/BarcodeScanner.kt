package com.swifterp.android

import android.Manifest
import android.animation.ValueAnimator
import android.app.Activity
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Rect
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.DialogProperties
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import com.google.zxing.BarcodeFormat
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.LuminanceSource
import com.google.zxing.MultiFormatReader
import com.google.zxing.ReaderException
import com.google.zxing.Result
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.multi.GenericMultipleBarcodeReader
import com.google.zxing.multi.qrcode.QRCodeMultiReader
import com.journeyapps.barcodescanner.CameraPreview
import com.journeyapps.barcodescanner.SourceData
import com.journeyapps.barcodescanner.camera.CameraSettings
import com.journeyapps.barcodescanner.camera.CenterCropStrategy
import com.journeyapps.barcodescanner.camera.PreviewCallback
import java.util.concurrent.Executors
import java.util.concurrent.RejectedExecutionException

@Composable
internal fun ScanButton(label: String, maxBytes: Int, enabled: Boolean = true, qrOnly: Boolean = false, onScan: (String) -> Unit) {
    val context = LocalContext.current
    var error by remember { mutableStateOf<String?>(null) }
    val camera = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        if (result.resultCode == Activity.RESULT_OK) {
            result.data?.getStringExtra(BarcodeScanActivity.VALUE)?.let(onScan)
        }
    }
    fun openCamera() {
        camera.launch(Intent(context, BarcodeScanActivity::class.java)
            .putExtra(BarcodeScanActivity.QR_ONLY, qrOnly)
            .putExtra(BarcodeScanActivity.LIMIT, maxBytes))
    }
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) openCamera() else error = "请在系统设置中允许 SwiftERP 使用相机，或手动输入。"
    }

    Action(label, enabled = enabled, icon = WorkspaceGlyph.Scan) {
        when {
            !context.packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY) ->
                error = "此设备没有可用的相机，请手动输入。"
            context.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED -> openCamera()
            else -> permission.launch(Manifest.permission.CAMERA)
        }
    }
    error?.let { message ->
        AlertDialog(
            onDismissRequest = {},
            properties = DialogProperties(dismissOnBackPress = false, dismissOnClickOutside = false),
            title = { Text("无法扫码") },
            text = { Text(message) },
            confirmButton = { Action("确定") { error = null } },
        )
    }
}

private enum class ScanMode(val label: String) { Target("准星扫描"), Select("点选条码") }

private data class ScanHit(val value: String, val x: Float, val y: Float)

private data class SelectionFrame(val bitmap: Bitmap, val hits: List<ScanHit>)

class BarcodeScanActivity : ComponentActivity() {
    private var finished = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) {
            finish()
            return
        }
        enableEdgeToEdge(statusBarStyle = SystemBarStyle.dark(android.graphics.Color.BLACK),
            navigationBarStyle = SystemBarStyle.dark(android.graphics.Color.BLACK))
        val qrOnly = intent.getBooleanExtra(QR_ONLY, false)
        val limit = intent.getIntExtra(LIMIT, 240)
        setContent {
            SwiftTheme {
                ScanScreen(qrOnly, limit)
            }
        }
    }

    @Composable
    private fun ScanScreen(qrOnly: Boolean, limit: Int) {
        var mode by remember { mutableStateOf(ScanMode.Target) }
        var selection by remember { mutableStateOf<SelectionFrame?>(null) }
        var error by remember { mutableStateOf<String?>(null) }
        var ready by remember { mutableStateOf(false) }
        var torch by remember { mutableStateOf(false) }
        var rejected by remember { mutableStateOf<String?>(null) }
        val hasTorch = packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_FLASH)
        fun accept(raw: String) {
            if (finished) return
            val value = if (qrOnly) raw else raw.trim()
            error = when {
                value.isEmpty() || (qrOnly && value != value.trim()) || value.any { it.isISOControl() || it == '\u2028' || it == '\u2029' } ->
                    "请扫描包含单行文本的条码或二维码。"
                value.toByteArray().size > limit -> "扫码内容超过此字段的长度限制。"
                else -> null
            }
            if (error != null) {
                rejected = raw
                return
            }
            finished = true
            setResult(RESULT_OK, Intent().putExtra(VALUE, value))
            finish()
        }
        val preview = remember {
            object : CameraPreview(this@BarcodeScanActivity) {
                override fun calculateFramingRect(container: Rect, surface: Rect): Rect =
                    Rect(container).apply { intersect(surface) }
            }.apply {
                setPreviewScalingStrategy(CenterCropStrategy())
                cameraSettings = CameraSettings().apply { focusMode = CameraSettings.FocusMode.CONTINUOUS }
            }
        }
        val frames = remember(preview) {
            CameraFrames(preview, qrOnly,
                onReady = { ready = it },
                onFailure = {
                    ready = false
                    error = "相机暂时不可用，请返回后重试。"
                },
                onTarget = { target ->
                    if (target == null && rejected != null) rejected = null
                    if (target != null && rejected != target) accept(target)
                },
                onSelection = { frame ->
                    selection = frame
                    preview.setTorch(false)
                    torch = false
                    preview.pause()
                },
            )
        }
        fun restart(next: ScanMode) {
            val frozen = selection != null
            selection = null
            mode = next
            error = null
            rejected = null
            frames.changeMode(next)
            if (frozen) preview.resume()
        }
        DisposableEffect(frames) {
            val observer = LifecycleEventObserver { _, event ->
                when (event) {
                    Lifecycle.Event.ON_RESUME -> preview.resume()
                    Lifecycle.Event.ON_PAUSE -> {
                        preview.setTorch(false)
                        torch = false
                        preview.pause()
                        selection = null
                        rejected = null
                    }
                    else -> Unit
                }
            }
            lifecycle.addObserver(observer)
            onDispose {
                lifecycle.removeObserver(observer)
                frames.close()
                preview.pause()
            }
        }
        Column(Modifier.fillMaxSize().background(Color.Black).safeDrawingPadding()) {
            Row(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Action("取消", icon = WorkspaceGlyph.Close, onClick = ::finish)
                Text("扫码", Modifier.weight(1f), color = Color.White, textAlign = TextAlign.Center,
                    style = MaterialTheme.typography.titleLarge)
                if (selection != null) {
                    Action("重新扫描") { restart(ScanMode.Select) }
                } else if (hasTorch) {
                    Action(if (torch) "关闭手电筒" else "打开手电筒", primary = torch, enabled = ready, icon = WorkspaceGlyph.Flashlight) {
                        torch = !torch
                        preview.setTorch(torch)
                    }
                } else Spacer(Modifier.size(51.dp))
            }
            BoxWithConstraints(Modifier.weight(1f).fillMaxWidth()) {
                AndroidView(factory = { preview }, modifier = Modifier.fillMaxSize())
                if (mode == ScanMode.Target && ready) ScanViewfinder()
                selection?.let { frame ->
                    Image(remember(frame.bitmap) { frame.bitmap.asImageBitmap() }, contentDescription = null,
                        modifier = Modifier.fillMaxSize(), contentScale = ContentScale.FillBounds)
                    frame.hits.forEachIndexed { index, hit ->
                        key(hit.value) {
                            val x = (maxWidth * hit.x - 24.dp).coerceIn(0.dp, (maxWidth - 48.dp).coerceAtLeast(0.dp))
                            val y = (maxHeight * hit.y - 24.dp).coerceIn(0.dp, (maxHeight - 48.dp).coerceAtLeast(0.dp))
                            Surface(onClick = { accept(hit.value) }, shape = CircleShape, color = Color.Transparent,
                                modifier = Modifier.offset(x, y).size(48.dp).semantics { contentDescription = "选择已识别条码 ${index + 1}" }) {
                                Box(contentAlignment = Alignment.Center) {
                                    Surface(Modifier.size(26.dp), shape = CircleShape, color = Color(0xff1465e0),
                                        border = BorderStroke(2.dp, Color.White)) {
                                        Box(contentAlignment = Alignment.Center) { Text("›", color = Color.White) }
                                    }
                                }
                            }
                        }
                    }
                }
            }
            Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                error?.let { ErrorBanner(it) }
                val hint = when {
                    selection != null -> "画面已暂停，轻点圆点选择条码"
                    !ready -> if (error == null) "正在打开相机…" else ""
                    mode == ScanMode.Target -> "将准星对准要扫描的条码或二维码"
                    else -> "将条码或二维码置于取景区"
                }
                Text(hint, Modifier.fillMaxWidth(), color = Color.White, textAlign = TextAlign.Center)
                ScanModeButtons(mode) { if (it != mode) restart(it) }
            }
        }
    }

    companion object {
        internal const val QR_ONLY = "qr-only"
        internal const val LIMIT = "limit"
        internal const val VALUE = "value"
    }
}

@Composable
private fun ScanModeButtons(mode: ScanMode, onSelect: (ScanMode) -> Unit) {
    Row(Modifier.fillMaxWidth().selectableGroup(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        ScanMode.entries.forEach { item ->
            val selected = mode == item
            Surface(Modifier.weight(1f), shape = RoundedCornerShape(14.dp),
                color = if (selected) Color(0xff2356d4) else Color(0xff22262d),
                border = BorderStroke(1.dp, if (selected) Color(0xff7294ef) else Color(0xff606772))) {
                Box(Modifier.selectable(selected, role = Role.RadioButton, onClick = { onSelect(item) })
                    .heightIn(min = 48.dp).padding(horizontal = 12.dp, vertical = 8.dp), contentAlignment = Alignment.Center) {
                    Text(item.label, color = Color.White, style = MaterialTheme.typography.titleSmall, textAlign = TextAlign.Center)
                }
            }
        }
    }
}

@Composable
private fun ScanViewfinder() {
    val motionEnabled = ValueAnimator.areAnimatorsEnabled()
    val sweep = if (motionEnabled) {
        rememberInfiniteTransition(label = "Viewfinder").animateFloat(0f, 1f,
            infiniteRepeatable(tween(1500, easing = FastOutSlowInEasing), RepeatMode.Reverse), label = "Sweep")
    } else null
    Canvas(Modifier.fillMaxSize()) {
        val width = (size.width * .76f).coerceAtMost(360.dp.toPx())
        val height = (width * .68f).coerceAtMost(size.height * .76f)
        val origin = center - Offset(width / 2, height / 2)
        val end = origin + Offset(width, height)
        val shade = Color.Black.copy(alpha = .4f)
        drawRect(shade, size = Size(size.width, origin.y))
        drawRect(shade, topLeft = Offset(0f, end.y), size = Size(size.width, size.height - end.y))
        drawRect(shade, topLeft = Offset(0f, origin.y), size = Size(origin.x, height))
        drawRect(shade, topLeft = Offset(end.x, origin.y), size = Size(size.width - end.x, height))
        drawRoundRect(Color.White.copy(alpha = .55f), origin, Size(width, height), CornerRadius(12.dp.toPx()), style = Stroke(1.dp.toPx()))
        sweep?.let {
            val inset = (height * .15f).coerceAtMost(18.dp.toPx())
            val y = origin.y + inset + it.value * (height - inset * 2)
            val left = Offset(origin.x + width * .06f, y)
            val right = Offset(end.x - width * .06f, y)
            val blue = Color(0xff66daff)
            drawLine(blue.copy(alpha = .26f), left, right, 7.dp.toPx(), cap = StrokeCap.Round)
            drawLine(blue, left, right, 2.dp.toPx(), cap = StrokeCap.Round)
        }
        for (axis in listOf(Offset(1f, 0f), Offset(0f, 1f))) {
            for (direction in listOf(-1f, 1f)) {
                val start = center + axis * (4.dp.toPx() * direction)
                val stop = center + axis * (13.dp.toPx() * direction)
                drawLine(Color.Black.copy(alpha = .8f), start, stop, 4.dp.toPx(), cap = StrokeCap.Round)
                drawLine(Color.White, start, stop, 2.dp.toPx(), cap = StrokeCap.Round)
            }
        }
    }
}

private class CameraFrames(
    private val preview: CameraPreview,
    qrOnly: Boolean,
    private val onReady: (Boolean) -> Unit,
    private val onFailure: () -> Unit,
    private val onTarget: (String?) -> Unit,
    private val onSelection: (SelectionFrame) -> Unit,
) : CameraPreview.StateListener {
    private val main = Handler(Looper.getMainLooper())
    private val worker = Executors.newSingleThreadExecutor()
    private val decoder = LiveBarcodeDecoder(qrOnly)
    private var mode = ScanMode.Target
    private var generation = 0
    private var pending: Int? = null
    private var nextFrame = 0
    private var closed = false

    init { preview.addStateListener(this) }

    fun changeMode(next: ScanMode) {
        mode = next
        generation++
    }

    override fun previewSized() = Unit
    override fun cameraClosed() = Unit
    override fun cameraError(error: Exception) = onFailure()

    override fun previewStarted() {
        if (closed) return
        onReady(true)
        request()
    }

    override fun previewStopped() {
        generation++
        pending = null
        onReady(false)
    }

    private fun request() {
        if (closed || pending != null || !preview.isPreviewActive) return
        val camera = preview.cameraInstance ?: return
        val crop = Rect(preview.previewFramingRect ?: return)
        val token = generation
        val frameId = ++nextFrame
        val currentMode = mode
        pending = frameId
        camera.requestPreview(object : PreviewCallback {
            override fun onPreview(sourceData: SourceData) {
                try {
                    worker.execute {
                        val hits = decoder.read(sourceData, crop, currentMode)
                        val selection = if (currentMode == ScanMode.Select && hits.isNotEmpty()) {
                            // Decode and display the same frame. Crop after rotation to preserve the marker coordinates.
                            SelectionFrame(sourceData.getBitmap(), hits)
                        } else null
                        main.post { complete(frameId, token, hits.firstOrNull()?.value, selection) }
                    }
                } catch (_: RejectedExecutionException) {
                    // The preview may hand back a frame as the activity closes.
                }
            }

            override fun onPreviewError(e: Exception) {
                main.postDelayed({ complete(frameId, token, null, null) }, 120)
            }
        })
    }

    private fun complete(frameId: Int, token: Int, target: String?, selection: SelectionFrame?) {
        if (closed || pending != frameId || !preview.isPreviewActive) return
        pending = null
        if (token == generation) {
            if (mode == ScanMode.Target) onTarget(target)
            if (selection != null) onSelection(selection)
        }
        request()
    }

    fun close() {
        closed = true
        main.removeCallbacksAndMessages(null)
        worker.shutdownNow()
    }
}

private class LiveBarcodeDecoder(qrOnly: Boolean) {
    private val formats = if (qrOnly) listOf(BarcodeFormat.QR_CODE) else listOf(
        BarcodeFormat.EAN_8, BarcodeFormat.EAN_13, BarcodeFormat.UPC_A, BarcodeFormat.UPC_E, BarcodeFormat.CODE_39,
        BarcodeFormat.CODE_128, BarcodeFormat.ITF, BarcodeFormat.QR_CODE, BarcodeFormat.DATA_MATRIX,
    )
    private val reader = MultiFormatReader().apply { setHints(mapOf(DecodeHintType.POSSIBLE_FORMATS to formats)) }
    private val multiple = GenericMultipleBarcodeReader(reader)
    private val qr = QRCodeMultiReader()
    fun read(frame: SourceData, crop: Rect, mode: ScanMode): List<ScanHit> {
        val width = if (frame.isRotated) frame.dataHeight else frame.dataWidth
        val height = if (frame.isRotated) frame.dataWidth else frame.dataHeight
        if (!crop.intersect(0, 0, width, height) || crop.width() < 16 || crop.height() < 16) return emptyList()
        frame.cropRect = crop
        val source = frame.createSource()
        return if (mode == ScanMode.Target) target(source)?.let(::listOf).orEmpty() else select(source)
    }

    private fun bitmap(source: LuminanceSource) = BinaryBitmap(HybridBinarizer(source))

    private fun target(source: LuminanceSource): ScanHit? {
        val x = source.width / 2f
        val y = source.height / 2f
        if (formats.size > 1) {
            val stripHeight = (source.height / 24).coerceAtLeast(5)
            val top = (y.toInt() - stripHeight).coerceAtLeast(0)
            val strip = source.crop(0, top, source.width, (stripHeight * 2).coerceAtMost(source.height - top))
            decode(strip)?.let { if (covers(it, x, y - top, strip.height)) return ScanHit(it.text, .5f, .5f) }
        }
        val result = decode(source)
        if (result != null && covers(result, x, y, source.height)) return ScanHit(result.text, .5f, .5f)
        if (result == null) return null
        val centered = candidates(bitmap(source)).firstOrNull { covers(it, x, y, source.height) } ?: return null
        return ScanHit(centered.text, .5f, .5f)
    }

    private fun decode(source: LuminanceSource): Result? = try {
        reader.decodeWithState(bitmap(source))
    } catch (_: ReaderException) {
        null
    } finally {
        reader.reset()
    }

    private fun covers(result: Result, x: Float, y: Float, height: Int): Boolean {
        val points = result.resultPoints?.filterNotNull().orEmpty()
        if (points.size < 2 || x !in points.minOf { it.x }..points.maxOf { it.x }) return false
        return if (result.barcodeFormat == BarcodeFormat.QR_CODE || result.barcodeFormat == BarcodeFormat.DATA_MATRIX) {
            y in points.minOf { it.y }..points.maxOf { it.y }
        } else {
            val tolerance = (height * .012f).coerceAtLeast(2f)
            y in (points.minOf { it.y } - tolerance)..(points.maxOf { it.y } + tolerance)
        }
    }

    private fun candidates(scene: BinaryBitmap): List<Result> {
        val results = mutableListOf<Result>()
        if (formats.size > 1) {
            try {
                results.addAll(multiple.decodeMultiple(scene, mapOf(DecodeHintType.POSSIBLE_FORMATS to formats)))
            } catch (_: ReaderException) {
                // A frame may contain no linear or matrix symbol.
            } finally {
                reader.reset()
            }
        }
        try {
            results.addAll(qr.decodeMultiple(scene))
        } catch (_: ReaderException) {
            // The general reader may have found everything in a mixed scene.
        }
        return results
    }

    private fun select(source: LuminanceSource): List<ScanHit> {
        return candidates(bitmap(source)).distinctBy { it.text }.mapNotNull { result ->
            val points = result.resultPoints?.filterNotNull().orEmpty()
            if (points.size < 2) return@mapNotNull null
            val x = (points.minOf { it.x } + points.maxOf { it.x }) / (2 * source.width)
            val y = (points.minOf { it.y } + points.maxOf { it.y }) / (2 * source.height)
            ScanHit(result.text, x, y)
        }
    }
}
