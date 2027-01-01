package client

import art.Pen

class Caller {
    int blend(Pen brush) {
        int x = brush.draw(1)
        return x + brush.draw(2)
    }
}
