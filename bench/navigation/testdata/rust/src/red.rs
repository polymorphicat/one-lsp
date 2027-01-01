use crate::api::Pen;

pub struct Red;

impl Pen for Red {
    fn draw(&self, n: i32) -> i32 {
        n + 1
    }
}
