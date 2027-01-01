use crate::api::Pen;

pub struct Blue;

impl Pen for Blue {
    fn draw(&self, n: i32) -> i32 {
        n + 2
    }
}
