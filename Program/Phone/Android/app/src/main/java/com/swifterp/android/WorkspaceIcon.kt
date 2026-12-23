package com.swifterp.android

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.unit.dp

internal enum class WorkspaceGlyph { Grid, Stock, Document, Catalog, Profile, Chart, Scan, Server, Chevron, Shield }

@Composable
internal fun WorkspaceIcon(glyph: WorkspaceGlyph, color: Color) {
    Canvas(Modifier.size(23.dp)) {
        val unit = size.width / 24f
        val stroke = 1.55f * unit
        fun point(x: Int, y: Int) = Offset(unit * x, unit * y)
        fun line(x1: Int, y1: Int, x2: Int, y2: Int) =
            drawLine(color, point(x1, y1), point(x2, y2), stroke, cap = StrokeCap.Round)
        fun frame(x: Int, y: Int, w: Int, h: Int) =
            drawRoundRect(color, point(x, y), Size(w * unit, h * unit), CornerRadius(2f * unit), style = Stroke(stroke))

        when (glyph) {
            WorkspaceGlyph.Scan -> {
                line(3, 9, 3, 3); line(3, 3, 9, 3)
                line(15, 3, 21, 3); line(21, 3, 21, 9)
                line(3, 15, 3, 21); line(3, 21, 9, 21)
                line(15, 21, 21, 21); line(21, 21, 21, 15)
                line(7, 8, 7, 16); line(12, 8, 12, 16); line(17, 8, 17, 16)
            }
            WorkspaceGlyph.Grid -> {
                frame(3, 3, 7, 7)
                frame(14, 3, 7, 7)
                frame(3, 14, 7, 7)
                frame(14, 14, 7, 7)
            }
            WorkspaceGlyph.Stock -> {
                frame(3, 5, 18, 15)
                line(3, 10, 21, 10)
                line(9, 13, 15, 13)
            }
            WorkspaceGlyph.Document -> {
                frame(5, 3, 14, 18)
                line(8, 9, 16, 9)
                line(8, 13, 16, 13)
                line(8, 17, 13, 17)
            }
            WorkspaceGlyph.Catalog -> {
                frame(3, 5, 18, 6)
                frame(5, 11, 14, 9)
                line(10, 14, 14, 14)
            }
            WorkspaceGlyph.Profile -> {
                drawCircle(color, 3.5f * unit, point(12, 7), style = Stroke(stroke))
                frame(5, 14, 14, 6)
            }
            WorkspaceGlyph.Shield -> {
                line(12, 3, 5, 6); line(5, 6, 5, 13); line(5, 13, 12, 21)
                line(12, 21, 19, 13); line(19, 13, 19, 6); line(19, 6, 12, 3)
                line(9, 12, 11, 14); line(11, 14, 15, 10)
            }
            WorkspaceGlyph.Server -> {
                frame(3, 4, 18, 7)
                frame(3, 13, 18, 7)
                line(7, 7, 9, 7)
                line(7, 16, 9, 16)
            }
            WorkspaceGlyph.Chevron -> {
                line(10, 7, 15, 12)
                line(15, 12, 10, 17)
            }
            WorkspaceGlyph.Chart -> {
                line(4, 20, 21, 20)
                line(7, 16, 7, 12)
                line(12, 16, 12, 5)
                line(17, 16, 17, 9)
            }
        }
    }
}
