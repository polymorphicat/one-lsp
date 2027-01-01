<?php
namespace Client;

use Art\Pen;

function blend(Pen $brush): int {
    $x = $brush->draw(1);
    return $x + $brush->draw(2);
}
