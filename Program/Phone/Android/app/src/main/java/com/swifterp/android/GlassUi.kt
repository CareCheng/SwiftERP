package com.swifterp.android

import android.animation.ValueAnimator
import android.app.UiModeManager
import android.os.Build
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsFocusedAsState
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.Text
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.BlurEffect
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.TileMode
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.layer.GraphicsLayer
import androidx.compose.ui.graphics.layer.drawLayer
import androidx.compose.ui.graphics.rememberGraphicsLayer
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

private val lightColors = lightColorScheme(
    primary = Color(0xff2457d4), onPrimary = Color.White, primaryContainer = Color(0xffe6eeff),
    onPrimaryContainer = Color(0xff204db2), secondaryContainer = Color(0xffe6eeff),
    onSecondaryContainer = Color(0xff204db2), background = Color(0xffedf2fa), surface = Color.White,
    surfaceVariant = Color(0xfff1f5fb), onSurface = Color(0xff17243b), onSurfaceVariant = Color(0xff50627d),
    outline = Color(0xff607591), outlineVariant = Color(0xffd8e2ef),
    errorContainer = Color(0xffffedf2), onErrorContainer = Color(0xffa62642),
)

private val darkColors = darkColorScheme(
    primary = Color(0xff9bb6ff), onPrimary = Color(0xff10264e), primaryContainer = Color(0xff283d65),
    onPrimaryContainer = Color(0xffb7caff), secondaryContainer = Color(0xff283d65),
    onSecondaryContainer = Color(0xffb7caff), background = Color(0xff101827), surface = Color(0xff192539),
    surfaceVariant = Color(0xff233249), onSurface = Color(0xfff1f5ff), onSurfaceVariant = Color(0xffb6c5dd),
    outline = Color(0xffa8bedb), outlineVariant = Color(0xff35475e),
    errorContainer = Color(0xff4c293b), onErrorContainer = Color(0xffffabba),
)

private val LocalSolidGlass = staticCompositionLocalOf { false }

@Composable
internal fun SwiftTheme(content: @Composable () -> Unit) {
    val context = LocalContext.current
    val systemMode = remember(context) { context.getSystemService(UiModeManager::class.java) }
    var contrast by remember { mutableFloatStateOf(0f) }
    if (Build.VERSION.SDK_INT >= 34 && systemMode != null) {
        DisposableEffect(context, systemMode) {
            val listener = UiModeManager.ContrastChangeListener { contrast = it }
            contrast = systemMode.contrast
            systemMode.addContrastChangeListener(context.mainExecutor, listener)
            onDispose { systemMode.removeContrastChangeListener(listener) }
        }
    }
    val colors = if (isSystemInDarkTheme()) darkColors else lightColors
    MaterialTheme(colorScheme = if (contrast >= 0.5f) colors.copy(outlineVariant = colors.outline) else colors) {
        CompositionLocalProvider(
            LocalSolidGlass provides (contrast >= 0.5f),
            LocalContentColor provides colors.onSurface,
            content = content,
        )
    }
}

@Composable
internal fun workspaceBackground(): Brush {
    val colors = MaterialTheme.colorScheme
    return Brush.linearGradient(
        if (LocalSolidGlass.current) listOf(colors.background, colors.background)
        else listOf(colors.primaryContainer, colors.background, colors.surfaceVariant),
    )
}

@Composable
internal fun supportsGlassBackdrop(): Boolean = Build.VERSION.SDK_INT >= 31 && !LocalSolidGlass.current

@Composable
internal fun Modifier.glass(
    backdrop: GraphicsLayer? = null,
    backdropOrigin: () -> Offset = { Offset.Zero },
): Modifier {
    val shape = RoundedCornerShape(25.dp)
    val colors = MaterialTheme.colorScheme
    val solid = LocalSolidGlass.current
    val sample = if (backdrop != null && supportsGlassBackdrop()) {
        val blurred = rememberGraphicsLayer()
        var position by remember { mutableStateOf(Offset.Zero) }
        Modifier.onGloballyPositioned { position = it.positionInRoot() }
            .drawWithCache {
                val spread = 22.dp.roundToPx()
                val radius = 15.dp.toPx()
                blurred.renderEffect = BlurEffect(radius, radius, TileMode.Clamp)
                val buffer = IntSize(size.width.toInt() + spread * 2, size.height.toInt() + spread * 2)
                onDrawBehind {
                    val inset = position - backdropOrigin()
                    blurred.record(size = buffer) {
                        translate(spread - inset.x, spread - inset.y) { drawLayer(backdrop) }
                    }
                    translate(-spread.toFloat(), -spread.toFloat()) { drawLayer(blurred) }
                }
            }
    } else Modifier
    val fill = if (solid) Brush.verticalGradient(listOf(colors.surface, colors.surface))
        else if (backdrop != null) Brush.verticalGradient(listOf(colors.surface.copy(alpha = .78f), colors.surface.copy(alpha = .69f)))
        else Brush.verticalGradient(listOf(colors.surface, colors.surface.copy(alpha = .93f)))
    val edge = if (solid) Brush.verticalGradient(listOf(colors.outline, colors.outline))
        else Brush.verticalGradient(listOf(colors.surface.copy(alpha = .95f), colors.outlineVariant))
    return shadow(4.dp, shape)
        .clip(shape)
        .then(sample)
        .background(fill)
        .border(1.dp, edge, shape)
}

@Composable
internal fun Modifier.appear(key: Any, dialog: Boolean = false): Modifier {
    val progress = remember(key) { Animatable(if (ValueAnimator.areAnimatorsEnabled()) 0f else 1f) }
    LaunchedEffect(progress) {
        progress.animateTo(1f, spring(dampingRatio = .88f, stiffness = 440f))
    }
    return graphicsLayer {
        alpha = progress.value.coerceIn(0f, 1f)
        translationY = (1f - progress.value) * (if (dialog) 18.dp else 7.dp).toPx()
        if (dialog) {
            scaleX = .975f + .025f * progress.value
            scaleY = scaleX
        }
    }
}

@Composable
internal fun Action(
    text: String,
    primary: Boolean = false,
    enabled: Boolean = true,
    modifier: Modifier = Modifier,
    icon: WorkspaceGlyph? = null,
    leadingIcon: WorkspaceGlyph? = null,
    onClick: () -> Unit,
) {
    val colors = MaterialTheme.colorScheme
    val shape = RoundedCornerShape(14.dp)
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectIsPressedAsState()
    val focused by interaction.collectIsFocusedAsState()
    val scale by animateFloatAsState(
        if (pressed && ValueAnimator.areAnimatorsEnabled()) .965f else 1f,
        spring(dampingRatio = .77f, stiffness = 680f), label = "Press",
    )
    val background = if (primary) colors.primary else colors.surfaceVariant
    val edge = if (focused) colors.primary else if (primary) colors.primary else colors.outlineVariant
    Box(
        modifier.heightIn(min = 48.dp).graphicsLayer { scaleX = scale; scaleY = scale }
            .alpha(if (enabled) 1f else .52f).clip(shape)
            .background(background).border(if (focused) 2.dp else 1.dp, edge, shape)
            .clickable(interactionSource = interaction, indication = null, enabled = enabled, role = Role.Button, onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 9.dp),
        contentAlignment = Alignment.Center,
    ) {
        val color = if (primary) colors.onPrimary else colors.onSurface
        if (icon != null) Box(Modifier.semantics { contentDescription = text }) { WorkspaceIcon(icon, color) }
        else Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            if (leadingIcon != null) WorkspaceIcon(leadingIcon, color)
            Text(text, color = color, fontWeight = FontWeight.SemiBold, style = MaterialTheme.typography.labelLarge)
        }
    }
}

@Composable
internal fun SectionTitle(text: String) {
    Text(text, modifier = Modifier.semantics { heading() }, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
}

@Composable
internal fun SelectionRow(
    title: String,
    detail: String? = null,
    glyph: WorkspaceGlyph? = null,
    enabled: Boolean = true,
    onClick: () -> Unit,
) {
    val colors = MaterialTheme.colorScheme
    Row(
        Modifier.fillMaxWidth().defaultMinSize(minHeight = 48.dp).clip(RoundedCornerShape(12.dp))
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .padding(horizontal = 10.dp, vertical = 9.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (glyph != null) WorkspaceIcon(glyph, colors.primary)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(title, style = MaterialTheme.typography.labelLarge,
                color = if (detail == null) colors.onSurface else colors.onSurfaceVariant)
            if (detail != null) Text(detail, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.SemiBold)
        }
        if (enabled) WorkspaceIcon(WorkspaceGlyph.Chevron, colors.onSurfaceVariant)
    }
}

@Composable
internal fun GlassToggle(label: String, checked: Boolean, modifier: Modifier = Modifier, enabled: Boolean = true, change: (Boolean) -> Unit) {
    val colors = MaterialTheme.colorScheme
    val shape = RoundedCornerShape(18.dp)
    val thumb by animateDpAsState(if (checked) 19.dp else 3.dp,
        spring(dampingRatio = .78f, stiffness = 560f), label = "Switch thumb")
    Row(
        modifier.fillMaxWidth().heightIn(min = 48.dp).clip(shape)
            .background(colors.surfaceVariant).border(1.dp, colors.outlineVariant, shape)
            .toggleable(value = checked, enabled = enabled, role = Role.Switch, onValueChange = change)
            .padding(horizontal = 13.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(label, modifier = Modifier.weight(1f), fontWeight = FontWeight.Medium)
        Box(Modifier.size(width = 42.dp, height = 26.dp)
            .background(if (checked) colors.primary else colors.outline, CircleShape),
            contentAlignment = Alignment.CenterStart) {
            Box(Modifier.offset(x = thumb).size(20.dp).shadow(1.dp, CircleShape)
                .background(if (checked) colors.onPrimary else colors.surface, CircleShape))
        }
    }
}

@Composable
internal fun BrandTitle(subtitle: String? = null) {
    val colors = MaterialTheme.colorScheme
    Row(horizontalArrangement = Arrangement.spacedBy(11.dp), verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.size(39.dp).background(colors.primary, RoundedCornerShape(13.dp)),
            contentAlignment = Alignment.Center) {
            WorkspaceIcon(WorkspaceGlyph.Stock, colors.onPrimary)
        }
        Column(verticalArrangement = Arrangement.spacedBy(1.dp)) {
            Text("SwiftERP", fontWeight = FontWeight.Bold, style = MaterialTheme.typography.titleLarge)
            if (subtitle != null) Text(subtitle, style = MaterialTheme.typography.labelMedium,
                color = colors.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}
