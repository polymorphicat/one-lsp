<?php
namespace Art;

class Red implements Pen {
    public function draw(int $n): int {
        return $n + 1;
    }
}
