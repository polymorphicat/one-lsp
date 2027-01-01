package client;

import art.Pen;

public class Caller {
    public int use(Pen brush) {
        int x = brush.draw(1);
        return x + brush.draw(2);
    }
}
