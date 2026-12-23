package com.swifterp.android

import android.Manifest
import android.content.pm.PackageManager
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.window.DialogProperties
import com.journeyapps.barcodescanner.ScanContract
import com.journeyapps.barcodescanner.ScanOptions

@Composable
internal fun ScanButton(label: String, maxBytes: Int, enabled: Boolean = true, qrOnly: Boolean = false, onScan: (String) -> Unit) {
    val context = LocalContext.current
    var error by remember { mutableStateOf<String?>(null) }
    val camera = rememberLauncherForActivityResult(ScanContract()) { result ->
        val raw = result.contents ?: return@rememberLauncherForActivityResult
        val value = if (qrOnly) raw else raw.trim()
        when {
            value.isEmpty() || (qrOnly && value != value.trim()) || value.any { it.isISOControl() || it == '\u2028' || it == '\u2029' } ->
                error = "请扫描包含单行文本的条码或二维码。"
            value.toByteArray().size > maxBytes -> error = "扫码内容超过此字段的长度限制。"
            else -> onScan(value)
        }
    }
    val options = remember {
        ScanOptions()
            .apply { if (qrOnly) setDesiredBarcodeFormats(ScanOptions.QR_CODE) else setDesiredBarcodeFormats(
                ScanOptions.EAN_8, ScanOptions.EAN_13, ScanOptions.UPC_A, ScanOptions.UPC_E,
                ScanOptions.CODE_39, ScanOptions.CODE_128, ScanOptions.ITF, ScanOptions.QR_CODE,
                ScanOptions.DATA_MATRIX,
            ) }
            .setPrompt("将条码或二维码放入取景框")
            .setBeepEnabled(false)
    }
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) camera.launch(options)
        else error = "请在系统设置中允许 SwiftERP 使用相机，或手动输入。"
    }

    Action(label, enabled = enabled, icon = WorkspaceGlyph.Scan) {
        when {
            !context.packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY) ->
                error = "此设备没有可用的相机，请手动输入。"
            context.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED ->
                camera.launch(options)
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
