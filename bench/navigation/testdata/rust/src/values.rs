pub struct Item {
    pub n: usize,
}

#[allow(non_snake_case)]
pub fn Item() -> Item {
    Item { n: 2 }
}

pub const MAX: usize = 8;
pub type Limit = usize;
pub enum Mode {
    Fast,
    Slow,
}
pub trait Active {}
pub struct Badge(pub usize);
pub mod inner {
    pub fn ping() {}
}
