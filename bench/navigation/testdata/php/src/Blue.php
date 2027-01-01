<?php
namespace Art;

class Blue implements Pen {
    public function draw(int $n): int {
        return $n + 2;
    }
}
