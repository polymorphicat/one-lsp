import { Pen } from './api.js';

/** @param {Pen} brush */
export function use(brush) {
    const x = brush.draw(1);
    return x + brush.draw(2);
}
