static int tone(int n) { return n; }
static int mute(int n) { return n; }

int unrelated(int n) { return tone(mute(n)); }
