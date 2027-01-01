import type { Pen } from './api'

export class Red implements Pen {
    draw(n: number) { return n + 1 }
}
