namespace Ink {
    public class Caller {
        public int Use(IPen brush) {
            int x = brush.Draw(1);
            return x + brush.Draw(2);
        }
    }
}
