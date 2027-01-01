from api import Pen


def use(brush: Pen) -> int:
    x = brush.draw(1)
    return x + brush.draw(2)
