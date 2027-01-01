import type { Pen } from './api'

export function use(brush: Pen) {
    const x = brush.draw(1)
    return x + brush.draw(2)
}
