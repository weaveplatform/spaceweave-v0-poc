// How a room or a zone is named, classed and filled. It is apart from the
// scene so a renderer can use it without importing the scene.

const ZONE_NAMES = { meet: 'Meeting', work: 'Work', social: 'Social', service: 'Service' };

// A zone is open plan: a tint of its use's colour over the slab, edged with a
// dash and no walls, so it reads as an area rather than a room whose walls
// went missing. A room is filled solid by its use and floor finish.
export const isZone = (r) => r.kind === 'zone';
export function spaceFill(r, palette, mix) {
  if (isZone(r)) return palette.zone[r.zone];
  if (r.floor === 'tile') return palette.floor.tile;
  if (r.floor === 'wood') return mix(palette.zone[r.zone], palette.floor.wood, 0.45);
  return palette.zone[r.zone];
}
export const spaceClass = (r) => (isZone(r) ? 'zone' : 'room');
export const spaceTip = (r) => `${ZONE_NAMES[r.zone]}${isZone(r) ? ' · open plan' : ''} · ${r.area.toFixed(1)} m²`;
