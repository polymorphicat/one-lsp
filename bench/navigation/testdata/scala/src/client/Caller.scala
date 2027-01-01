package client

import art.Pen

object Caller {
  def blend(brush: Pen): Int = {
    val x = brush.draw(1)
    x + brush.draw(2)
  }
}
