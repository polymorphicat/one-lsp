package ink

func Use(brush Pen) int {
	x := brush.Draw(1)
	return x + brush.Draw(2)
}
