import type { Pen } from './api'

export class Blue implements Pen {
    draw(n: number) { return n + 2 }
}
