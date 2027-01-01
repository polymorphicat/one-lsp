const Pen = @import("pen.zig").Pen;

pub fn blend(brush: Pen) i32 {
    const x = brush.draw(1);
    return x + brush.draw(2);
}
