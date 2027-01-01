pub const Pen = struct {
    offset: i32,

    pub fn draw(self: Pen, n: i32) i32 {
        return n + self.offset;
    }
};
