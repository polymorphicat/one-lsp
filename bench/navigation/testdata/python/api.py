from abc import ABC, abstractmethod


class Pen(ABC):
    @abstractmethod
    def draw(self, n: int) -> int:
        raise NotImplementedError
