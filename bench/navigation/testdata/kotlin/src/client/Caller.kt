package client

import art.Pen

fun blend(brush: Pen): Int {
    val x = brush.draw(1)
    return x + brush.draw(2)
}
