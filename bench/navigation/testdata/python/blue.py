from api import Pen


class Blue(Pen):
    def draw(self, n: int) -> int:
        return n + 2
