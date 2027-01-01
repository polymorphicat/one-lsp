package ink

type Blue struct{}

func (*Blue) Draw(n int) int { return n + 2 }
