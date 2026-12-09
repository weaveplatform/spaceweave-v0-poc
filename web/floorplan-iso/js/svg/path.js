// SVG path data in drawing units, to a tenth of a unit.
import { PX_PER_M } from '../frame.js';

export const fmt = (v) => (Math.round(v * PX_PER_M * 10) / 10).toString();
export const pathOf = (pts) => `M${pts.map((p) => `${fmt(p[0])},${fmt(p[1])}`).join('L')}Z`;
