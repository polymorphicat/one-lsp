package ink

type Noise struct{}

func (Noise) Draw(s string) int { return len(s) }
func (Noise) Wipe(n int) int    { return n }
