use crate::values::Item as Handle;
use crate::values::{
    Active as Runner, Badge as Ticket, Limit as Units, MAX as TOP, Mode as Choice,
    inner as nested,
};

pub fn inspect<T: Runner>() -> Units {
    let entry: Handle = Handle();
    let _ = Ticket(entry.n);
    let _ = Choice::Fast;
    nested::ping();
    TOP
}

pub mod other {
    #[allow(non_snake_case)]
    pub fn Handle() {}
    pub const TOP: usize = 1;

    pub fn unrelated() -> usize {
        Handle();
        TOP
    }
}
