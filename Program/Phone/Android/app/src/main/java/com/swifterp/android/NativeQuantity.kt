package com.swifterp.android

internal object NativeQuantity {
    init {
        System.loadLibrary("swifterp_stock")
    }

    external fun parse(value: String): Long
    external fun format(units: Long): String?
}
