pub mod api;
pub mod blue;
pub mod noise;
pub mod red;

use api::Pen;

pub fn blend(brush: &dyn Pen) -> i32 {
    let x = brush.draw(1);
    x + brush.draw(2)
}

pub mod aliases;
pub mod values;
