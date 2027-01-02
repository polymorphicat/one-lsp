import Ink

func blend(_ brush: Pen) -> Int {
    let x = Ink.draw(brush)
    return x + draw(brush)
}
