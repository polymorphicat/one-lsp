from api import Pen


class Red(Pen):
    def draw(self, n: int) -> int:
        return n + 1
