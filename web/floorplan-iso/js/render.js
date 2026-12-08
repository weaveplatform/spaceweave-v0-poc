// D3 renderer: projects the prisms for the current view state, orders them,
// and joins the resulting faces to SVG paths. Everything is redrawn from state
// on each frame, so animations only need to tween numbers in the state.

import { makeView } from './projection.js';
import { deskTargets, createDeskHighlight } from './desks.js';
import { createRoomCutaway } from './cutaway.js';
import {
  wallPrisms, balustradePrisms, furniturePrisms, projectPrism, createItemOrderer, centroid, polygonArea, floorFootprint, projectFootprint,
} from './geometry.js';

const d3 = globalThis.d3;

const PX_PER_M = 40;
const PLINTH = 0.22;
const TILE = 0.3;
// The grid line's width in screen pixels.
const TILE_LINE = 0.6;
// Must equal stdDeviation in #soft-shadow: the picture of the shadow and the
// live filter it replaces have to be the same blur.
const SHADOW_BLUR = 14;
// The blurred picture has no fine detail, so it is drawn at a quarter of its
// size.
const SHADOW_SCALE = 0.25;
// A floor large enough to pass this would cost more to blur and encode than
// the shadow is worth; the picture's scale is lowered instead.
const SHADOW_MAX_PIXELS = 4e6;

// Only big surfaces get pencil hatching: hatching every chair face doubles the
// path count for detail too small to read.
const HATCHED = new Set(['wall', 'cabinet', 'counter', 'appliance', 'door', 'plinth']);

const ZONE_NAMES = { meet: 'Meeting', work: 'Work', social: 'Social', service: 'Service' };

// A zone is open plan: a tint of its use's colour over the slab, edged with a
// dash and no walls, so it reads as an area rather than a room whose walls
// went missing. A room is filled solid by its use and floor finish.
// selectionDelta names what a change of selection touched, so the scene
// restyles those items' faces rather than every face on the floor.
export function selectionDelta(before, after) {
  return {
    added: [...after].filter((id) => !before.has(id)),
    removed: [...before].filter((id) => !after.has(id)),
  };
}

export const isZone = (r) => r.kind === 'zone';
export function spaceFill(r, palette, mix) {
  if (isZone(r)) return palette.zone[r.zone];
  if (r.floor === 'tile') return palette.floor.tile;
  if (r.floor === 'wood') return mix(palette.zone[r.zone], palette.floor.wood, 0.45);
  return palette.zone[r.zone];
}
// A selected face is shown by its colour, not a CSS filter: a filter per path is
// re-run on every redraw and made zoom with everything selected 5x slower. The
// numbers are the filter's, and brightness is applied before saturate (each
// clamped) because the other order paints bright fills differently.
export const SELECTED_BRIGHTNESS = 1.15;
export const SELECTED_SATURATION = 1.2;
const selectedFills = new Map();
const clamp255 = (v) => Math.min(255, Math.max(0, v));
export function selectedFill(fill) {
  const cached = selectedFills.get(fill);
  if (cached !== undefined) return cached;
  let rgb = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(fill)?.slice(1).map((h) => parseInt(h, 16));
  if (!rgb) {
    const c = typeof fill === 'string' ? globalThis.d3?.color(fill) : null;
    if (c) rgb = [c.r, c.g, c.b];
  }
  let out = fill;
  if (rgb) {
    const [r, g, b] = rgb.map((v) => clamp255(v * SELECTED_BRIGHTNESS));
    const s = SELECTED_SATURATION;
    const mixed = [
      (0.213 + 0.787 * s) * r + (0.715 - 0.715 * s) * g + (0.072 - 0.072 * s) * b,
      (0.213 - 0.213 * s) * r + (0.715 + 0.285 * s) * g + (0.072 - 0.072 * s) * b,
      (0.213 - 0.213 * s) * r + (0.715 - 0.715 * s) * g + (0.072 + 0.928 * s) * b,
    ];
    out = '#' + mixed.map((v) => Math.round(clamp255(v)).toString(16).padStart(2, '0')).join('');
  }
  selectedFills.set(fill, out);
  return out;
}
export const spaceClass = (r) => (isZone(r) ? 'zone' : 'room');
export const spaceTip = (r) => `${ZONE_NAMES[r.zone]}${isZone(r) ? ' · open plan' : ''} · ${r.area.toFixed(1)} m²`;

// nodes is the layer's complete child list, in paint order. D3's order uses
// compareDocumentPosition for every pair; that is costly across thousands of
// SVG furniture faces. Immediate sibling identity gives the same final order.
export function orderSiblings(parent, nodes) {
  let next = null;
  for (let i = nodes.length - 1; i >= 0; i--) {
    const node = nodes[i];
    if (node.nextSibling !== next) parent.insertBefore(node, next);
    next = node;
  }
}

const fmt = (v) => (Math.round(v * PX_PER_M * 10) / 10).toString();
const pathOf = (pts) => `M${pts.map((p) => `${fmt(p[0])},${fmt(p[1])}`).join('L')}Z`;

// Skins are CSS custom properties on the stage (see styles.css and skins.js),
// so the renderer reads its colours and knobs from there on every skin change.
function readPalette(el) {
  const css = getComputedStyle(el);
  const v = (name) => css.getPropertyValue(`--${name}`).trim();
  const num = (name, fallback) => {
    const n = parseFloat(v(name));
    return Number.isFinite(n) ? n : fallback;
  };
  return {
    shadeMin: num('shade-min', 0.1),
    shadeMax: num('shade-max', 0.65),
    hatch: num('hatch', 0) > 0,
    shape: { corner: num('corner', 0), facets: Math.max(1, num('facets', 1)) },
    wall: v('wall'), wallCap: v('wall-cap'), glass: v('glass'), door: v('door'),
    wood: v('wood'), metal: v('metal'), fabric: v('fabric'), fabricB: v('fabric-b'),
    cabinet: v('cabinet'), counter: v('counter'), steel: v('steel'), appliance: v('appliance'),
    board: v('board'), ceramic: v('ceramic'), pot: v('pot'), plant: v('plant'), plantLight: v('plant-light'),
    plinth: v('plinth'),
    zone: { meet: v('zone-meet'), work: v('zone-work'), social: v('zone-social'), service: v('zone-service') },
    floor: { wood: v('floor-wood'), tile: v('floor-tile') },
    shadow: num('shadow-opacity', 0) > 0,
    // formatHex() is the grid line's colour and opacity its transparency:
    // the two are applied apart, see the grid group in drawGround.
    tileLine: d3.color(v('tile-line')),
  };
}

// tileCell is one floor tile as the view draws it. (a, b) and (c, d) are the
// tile's two edges on screen, in the picture's units. wx and wy are the
// widths, as a fraction of a tile, that make a grid line TILE_LINE / k wide
// in those units, which is TILE_LINE pixels on screen at zoom level k. A line
// of constant x is wx of a tile wide measured along x, but its width on
// screen is measured square to the line, hence the tile's area over the
// length of the edge the line runs along.
export function tileCell(view, k) {
  const o = view.project(0, 0, 0);
  const u = view.project(1, 0, 0);
  const v = view.project(0, 1, 0);
  const a = TILE * PX_PER_M * (u[0] - o[0]);
  const b = TILE * PX_PER_M * (u[1] - o[1]);
  const c = TILE * PX_PER_M * (v[0] - o[0]);
  const d = TILE * PX_PER_M * (v[1] - o[1]);
  const area = Math.abs(a * d - b * c);
  return {
    a, b, c, d,
    wx: (TILE_LINE / k) * Math.hypot(c, d) / area,
    wy: (TILE_LINE / k) * Math.hypot(a, b) / area,
  };
}

// layerTransform is the CSS transform that shows a picture drawn at the zoom
// transform `base` where `current` would draw it. It assumes the element it
// is applied to has transform-origin 0 0, as #stage.moving-layer does.
export function layerTransform(base, current) {
  const r = current.k / base.k;
  return `translate(${current.x - r * base.x}px, ${current.y - r * base.y}px) scale(${r})`;
}

// How long after a wheel zoom ends the picture is redrawn. It must stay below
// d3-zoom's own 150 ms wheel idle, or a slow scroll would feel the wait twice.
export const SETTLE_MS = 120;

// createGesture tracks one camera movement from its first step to its redraw.
// A gesture begins at the first movement, never at a press: d3-zoom reports a
// start and an end for a plain click, and a click must not promote the layer.
// Only a wheel zoom waits to settle (release(true)), because wheel events
// arrive in bursts and each burst would otherwise redraw the floor; a drag or
// a tween settles as it ends. Every 'start' is followed by exactly one
// 'settle'.
export function createGesture({ settleMs, onPhase, setTimer = setTimeout, clearTimer = clearTimeout }) {
  let state = 'idle';
  let timer = null;
  const settle = () => { timer = null; state = 'idle'; onPhase('settle'); };
  return {
    move() {
      if (state === 'moving') return;
      if (state === 'released') { clearTimer(timer); timer = null; state = 'moving'; onPhase('resume'); return; }
      state = 'moving';
      onPhase('start');
    },
    // A release while released is real: a click straight after a wheel zoom
    // makes d3-zoom report an end again. It must not restart the wait.
    release(wait) {
      if (state !== 'moving') return;
      onPhase('release');
      if (wait) { state = 'released'; timer = setTimer(settle, settleMs); } else settle();
    },
    flush() {
      if (state === 'idle') return;
      if (state === 'moving') onPhase('release');
      else clearTimer(timer);
      settle();
    },
    get active() { return state !== 'idle'; },
  };
}

// Tooltip requests arrive on every pointer event; placing each one would read
// the stage's box straight after the previous write and force a layout inside
// the handler. Only the latest request is placed, once, in the next frame.
export function createTipPlacer({ read, write, frame = requestAnimationFrame, cancel = cancelAnimationFrame }) {
  let request = null, waiting = null;
  return {
    show(next) {
      request = next;
      if (waiting !== null) return;
      waiting = frame(() => {
        waiting = null;
        const current = request;
        request = null;
        if (current) write(current, read(current));
      });
    },
    hide() {
      if (waiting !== null) { cancel(waiting); waiting = null; }
      request = null;
      write(null);
    },
  };
}

export function createScene({ svg: svgEl, tooltip: tooltipEl, styleRoot, plan, onStats, onSelect, onGesture }) {
  const svg = d3.select(svgEl);
  const tooltip = d3.select(tooltipEl);
  const W = plan.WIDTH;
  const D = plan.DEPTH;
  const footprint = floorFootprint(plan);
  const opts = { thickness: plan.THICKNESS, width: W, depth: D, outline: plan.OUTLINE ?? null, footprint: plan.FOOTPRINT ?? null };
  const voids = plan.VOIDS ?? [];
  const maxDist = Math.hypot(W, D);
  const distFromEntrance = (x, y) => Math.hypot(x - plan.ENTRANCE[0], y - plan.ENTRANCE[1]) / maxDist;

  let palette = readPalette(styleRoot);
  let shadeCache = new Map();

  // Filters and patterns that skins switch on through CSS (--solids-filter) or
  // the hatch flag. Their colours come from the same custom properties.
  const defs = svg.append('defs').html(`
    <filter id="sketch" x="-5%" y="-5%" width="110%" height="110%">
      <feTurbulence type="fractalNoise" baseFrequency="0.035" numOctaves="2" seed="7" result="noise"/>
      <feDisplacementMap in="SourceGraphic" in2="noise" scale="2.6" xChannelSelector="R" yChannelSelector="G"/>
    </filter>
    <filter id="glow" x="-10%" y="-10%" width="120%" height="120%">
      <feGaussianBlur in="SourceGraphic" stdDeviation="2.2" result="blur"/>
      <feMerge><feMergeNode in="blur"/><feMergeNode in="SourceGraphic"/></feMerge>
    </filter>
    <filter id="soft-shadow" x="-20%" y="-20%" width="140%" height="140%">
      <feGaussianBlur stdDeviation="14"/>
    </filter>
    <pattern id="hatch-light" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(55)">
      <line x1="0" y1="0" x2="0" y2="6" style="stroke: var(--edge); stroke-opacity: .35; stroke-width: .7"/>
    </pattern>
    <pattern id="hatch-dark" width="3.5" height="3.5" patternUnits="userSpaceOnUse" patternTransform="rotate(55)">
      <line x1="0" y1="0" x2="0" y2="3.5" style="stroke: var(--edge); stroke-opacity: .55; stroke-width: .8"/>
    </pattern>`);

  const root = svg.append('g').attr('class', 'viewport');
  const gShadow = root.append('g').attr('class', 'shadow');
  const gBase = root.append('g').attr('class', 'base');
  const gFloors = root.append('g').attr('class', 'floors');
  const gTiles = root.append('g').attr('class', 'tiles');
  // The hover tint sits under the solids so furniture stays legible; only the
  // outline is drawn on top.
  const gHoverFill = root.append('g').attr('class', 'hover-fill');
  const gSolids = root.append('g').attr('class', 'solids');
  const gOverlay = root.append('g').attr('class', 'overlay');
  // The layout editor's footprint outlines and lasso, above the solids.
  const gEdit = root.append('g').attr('class', 'edit-overlay');
  const gLabels = root.append('g').attr('class', 'labels');
  tooltip.selectAll('*').remove();
  const tipTitle = tooltip.append('strong'), tipDetail = tooltip.append('span');
  let tipName, tipText, tipHidden = true;
  // The read runs at the start of a frame, before anything has been written, so
  // it does not force a layout; its box must not be cached across frames
  // because the stage moves when the page scrolls in the narrow layout.
  const tip = createTipPlacer({
    read(request) {
      const { clientX, clientY, target } = request;
      if (Number.isFinite(clientX) && Number.isFinite(clientY)) {
        const box = svgEl.parentElement.getBoundingClientRect();
        return [clientX - box.left - svgEl.parentElement.clientLeft, clientY - box.top - svgEl.parentElement.clientTop];
      }
      const box = target.getBoundingClientRect(), parent = svgEl.parentElement.getBoundingClientRect();
      return [box.left + box.width / 2 - parent.left, box.top - parent.top];
    },
    write(request, position) {
      if (!request) {
        // A hide while hidden writes nothing, so it cannot dirty the page.
        if (!tipHidden) { tooltip.attr('hidden', true); tipHidden = true; }
        return;
      }
      const { title, detail } = request, [x, y] = position;
      if (tipName !== title) { tipTitle.text(title); tipName = title; }
      if (tipText !== detail) { tipDetail.text(detail); tipText = detail; }
      tooltip.attr('hidden', null)
        .style('left', `${x + 14}px`).style('top', `${y + 14}px`);
      tipHidden = false;
    },
  });
  const targets = deskTargets(plan.furniture);
  const deskByIndex = new Map(targets.map(desk => [desk.index, desk]));
  const desks = createDeskHighlight({
    container: gSolids.node(), svg: svgEl, targets,
    show(event, desk, selected) {
      // While the layout editor is open, desks are furniture to move, not
      // desks to book: their review tooltip would only get in the way.
      if (svgEl.classList.contains('editing')) return;
      if (hovered) { hovered = null; drawHover(); }
      showTooltip(event, desk.label, selected ? 'Selected · Click again or Esc to clear' : 'Click to select · Esc clears selection');
    },
    hide() { tip.hide(); },
    // Hover work waits for the gesture to end; the browser still finds the
    // element under the pointer, so clicks land where they always did.
    paused: () => svgEl.classList.contains('gesturing'),
    onSelect(desk) { onSelect?.(desk ? { type: 'desk', id: desk.id } : null); },
  });

  // Labels keep a constant on-screen size: CSS divides their font size by the
  // zoom scale, so a 46 m clinic fitted to the window stays as readable as a
  // 19 m office.
  //
  // applyTransform is the only code that writes the real transform, and base
  // is what it last wrote: the transform the picture is drawn at.
  let base = { x: 0, y: 0, k: 1 };
  function applyTransform(t) {
    root.attr('transform', t);
    root.style('--zoom-k', t.k);
    base = { x: t.x, y: t.y, k: t.k };
    // Before the first frame there are no lines to size; drawGround sizes
    // them for base.k when it draws them.
    if (gridK !== null && gridK !== base.k) sizeGrid(lastView);
  }

  // The behaviour is bound to the stage's parent, not the <svg>: d3-zoom
  // measures the pointer against the element it is bound to, and against an
  // element that is itself being moved each position would be read in the
  // moved frame and the pan would fight itself. The parent has the same box
  // and is never transformed.
  const zoomTarget = d3.select(svgEl.parentElement);
  const defaultPan = (event) => (!event.ctrlKey || event.type === 'wheel') && !event.button;
  // The parent also holds the toolbar, legend and edit bar; input on them
  // must not move the camera.
  const onStage = (filter) => (event) => svgEl.contains(event.target) && filter(event);

  function clearLayer() {
    svgEl.style.removeProperty('transform');
    if (!svgEl.getAttribute('style')) svgEl.removeAttribute('style');
  }

  // While a gesture runs, nothing inside the SVG is rewritten: the finished
  // picture is moved as one composited layer, and the real transform is
  // written once when the gesture settles.
  function onPhase(phase) {
    // The hover handlers read this class; it is a marker, not a style hook.
    if (phase === 'start' || phase === 'resume') { svgEl.classList.add('gesturing'); tip.hide(); }
    else if (phase === 'release') svgEl.classList.remove('gesturing');
    if (phase === 'start') svgEl.classList.add('moving-layer');
    else if (phase === 'settle') {
      applyTransform(d3.zoomTransform(zoomTarget.node()));
      clearLayer();
      svgEl.classList.remove('moving-layer');
    }
    onGesture?.(phase);
  }
  const gesture = createGesture({ settleMs: SETTLE_MS, onPhase });

  // An instant fit is followed by a redraw in the same frame (the elevation
  // slider fits on every input event), so it writes the real transform rather
  // than moving the layer.
  let instant = false;
  const zoom = d3.zoom().scaleExtent([0.2, 12]).filter(onStage(defaultPan)).on('zoom', (e) => {
    if (instant) {
      applyTransform(e.transform);
      // The picture has just been redrawn at the new base, so a layer offset
      // left by a gesture still settling would move it twice.
      if (gesture.active) clearLayer();
      return;
    }
    gesture.move();
    svgEl.style.transform = layerTransform(base, e.transform);
  });
  // Only a wheel gesture's end carries a wheel event; a tween's carries none.
  zoom.on('end', (e) => gesture.release(e.sourceEvent?.type === 'wheel'));
  zoomTarget.call(zoom).on('dblclick.zoom', null);
  svg.on('click.selection', event => {
    if (!event.defaultPrevented && !event.target.closest('.floors path,[data-desk-id]')) onSelect?.(null);
  });

  // ---- static geometry, built once (walls rebuild when their height changes)
  let id = 0;
  const tag = (list, extra) => list.map((p) => {
    const c = centroid(p.poly);
    return { ...p, ...extra, id: id++, c };
  });

  // Furniture shape depends on the skin (rounded corners, facet count), so it is
  // rebuilt when a skin changes it.
  //
  // Each item's prisms are kept by its id, so the layout editor can rebuild
  // only the items it changed. Every prism carries its item's id; desks also
  // carry the desk id the desk highlight uses.
  let items = plan.furniture;
  const deskIdOf = new Map(plan.furniture.map((item, index) => [item.id ?? index, deskByIndex.get(index)?.id]));
  let prismsOf = new Map();
  // Item id to the set of its path nodes in gSolids, so a selection change
  // visits only the items it names.
  const itemPaths = new Map();
  const forgetPath = (node, id) => {
    const set = id && itemPaths.get(id);
    if (!set) return;
    set.delete(node);
    if (!set.size) itemPaths.delete(id);
  };
  let furniture = [];
  let furnitureShape = null;
  const itemKey = (item, index) => item.id ?? index;
  function prismsFor(item, index, shape) {
    const key = itemKey(item, index);
    return tag(furniturePrisms(item, shape), {
      kind: 'furniture', delay: 0.42 + 0.38 * distFromEntrance(item.x, item.y),
      deskId: deskIdOf.get(key), itemId: item.id,
    });
  }
  function buildFurniture(shape) {
    if (furnitureShape && furnitureShape.corner === shape.corner && furnitureShape.facets === shape.facets) return;
    furnitureShape = shape;
    prismsOf = new Map(items.map((item, index) => [itemKey(item, index), prismsFor(item, index, shape)]));
    furniture = [...prismsOf.values()].flat();
  }
  buildFurniture(palette.shape);
  const peopleOf = (list) => list.filter((f) => f.label).map((f) => ({ name: f.label, x: f.x, y: f.y }));
  let people = peopleOf(items);

  let wallCache = { H: null, solids: [], leaves: [] };
  function wallsFor(H) {
    if (wallCache.H !== H) {
      const { solids: walls, leaves } = wallPrisms(plan.walls, H, opts);
      const solids = walls.concat(balustradePrisms(voids, H));
      const delayed = (list) => tag(list, {}).map((p) => ({ ...p, delay: 0.38 * distFromEntrance(...p.c) }));
      wallCache = { H, solids: delayed(solids), leaves: delayed(leaves).map((p) => ({ ...p, delay: p.delay + 0.3 })) };
    }
    return wallCache;
  }

  const holes = footprint.flatMap((polygon) => polygon.slice(1));

  const rooms = plan.rooms.map((r) => ({ ...r, area: polygonArea(r.polygon), c: r.label ?? centroid(r.polygon) }));
  const roomsById = new Map(rooms.map(r => [r.id, r]));
  const roomCutaways = createRoomCutaway(plan.walls, plan.THICKNESS);
  let exteriorCuts = new Set(), exteriorAt = {};
  function exteriorCutaways(solids, view) {
    if (exteriorAt.solids !== solids || exteriorAt.theta !== view.theta || exteriorAt.phi !== view.phi) {
      const [vx, vy] = view.toViewer, length = Math.hypot(vx, vy);
      exteriorCuts = new Set(solids.filter(p => p.outward && length > 1e-6 &&
        (p.outward[0] * vx + p.outward[1] * vy) / length > 0.3).map(p => p.wallId));
      exteriorAt = { solids, theta: view.theta, phi: view.phi };
    }
    return exteriorCuts;
  }

  // Tiled areas, each gridded over its bounding box. A zone is a tint, not a
  // finish, so it gets none.
  const tiled = [...plan.rooms.filter((r) => !isZone(r)), ...plan.floorPatches].filter((r) => r.floor === 'tile').map((area) => {
    const xs = area.polygon.map((p) => p[0]);
    const ys = area.polygon.map((p) => p[1]);
    return { x0: Math.min(...xs), x1: Math.max(...xs), y0: Math.min(...ys), y1: Math.max(...ys) };
  });

  // The grid is a pattern fill per area, not a line per tile: one fill to
  // paint, and a change of view moves two transforms per area instead of
  // rebuilding every line. Lines of constant x and of constant y stop at
  // different edges of the bounding box, so each direction has its own
  // pattern and its own filled rectangle. A pattern's unit square is one
  // tile, and it starts half a tile in so that the line, drawn down the
  // middle of the square, falls one whole tile from the edge.
  const GRID_Z = 0.003;
  const gridPatterns = tiled.flatMap((area, i) => ['x', 'y'].map((axis) => {
    const pattern = defs.append('pattern').attr('id', `tile-${axis}-${i}`)
      .attr('patternUnits', 'userSpaceOnUse').attr('width', 1).attr('height', 1);
    const rect = pattern.append('rect').attr('x', 0).attr('y', 0).attr('width', 1).attr('height', 1);
    return { area, axis, pattern, rect };
  }));
  const gridFills = tiled.flatMap(({ x0, x1, y0, y1 }, i) => [
    ...(x0 + TILE < x1 - 0.05 ? [{ id: `x-${i}`, fill: `url(#tile-x-${i})`, box: [x0 + TILE / 2, x1 - 0.05, y0, y1] }] : []),
    ...(y0 + TILE < y1 - 0.05 ? [{ id: `y-${i}`, fill: `url(#tile-y-${i})`, box: [x0, x1, y0 + TILE / 2, y1 - 0.05] }] : []),
  ]);
  // The zoom level the pattern rects are sized for; null until they are.
  let gridK = null;
  // Sized for base.k, never the live zoom level: during a camera glide the
  // picture is scaled as a layer from base, so only base.k leaves the lines
  // TILE_LINE wide when the glide settles.
  function sizeGrid(view) {
    const cell = tileCell(view, base.k);
    // A line as wide as its tile fills it, and the pattern clips anything
    // wider, so 1 draws the same. The comparison also catches the view seen
    // edge-on, where a tile has no area and the width is not a number.
    const wx = cell.wx < 1 ? cell.wx : 1;
    const wy = cell.wy < 1 ? cell.wy : 1;
    for (const { axis, rect } of gridPatterns) {
      if (axis === 'x') rect.attr('x', 0.5 - wx / 2).attr('width', wx);
      else rect.attr('y', 0.5 - wy / 2).attr('height', wy);
    }
    gridK = base.k;
    return cell;
  }

  // ---- shading
  function shade(mat, face, view) {
    if (face.side === 'top') return mat === 'wall' ? palette.wallCap : palette[mat];
    // Light from the camera's right: faces turned that way are brightest.
    const nx = view.screenNormalX(face.nx, face.ny);
    const { shadeMin, shadeMax } = palette;
    const k = Math.round((shadeMin + (shadeMax - shadeMin) * (1 - (nx + 1) / 2)) * 50) / 50;
    const key = `${mat}|${k}`;
    let c = shadeCache.get(key);
    if (!c) {
      c = d3.color(palette[mat]).darker(k).formatHex();
      shadeCache.set(key, c);
    }
    return c;
  }

  // Ground geometry stays fixed while the build changes prism heights.
  function drawGround(view) {
    // Ground shadow (skins with --shadow-opacity), base slab and floors
    // The picture of the shadow is made from this d, so its box is measured
    // in d's units: screen metres times PX_PER_M.
    const box = [Infinity, Infinity, -Infinity, -Infinity];
    const shadowPath = footprint.map(([ring]) => pathOf(ring.map(([x, y]) => {
      const [sx, sy] = view.project(x, y, -PLINTH);
      const p = [sx + 0.3, sy + 0.55];
      box[0] = Math.min(box[0], p[0] * PX_PER_M); box[1] = Math.min(box[1], p[1] * PX_PER_M);
      box[2] = Math.max(box[2], p[0] * PX_PER_M); box[3] = Math.max(box[3], p[1] * PX_PER_M);
      return p;
    }))).join('');
    gShadow.selectAll('path').data([0]).join('path').attr('d', shadowPath);
    shadowShape = { d: shadowPath, box };

    // A void is a hole through the slab's top. Under the hole, drawn first so
    // the slab hides all but what shows through it: the hole's sides at slab
    // level, then its floor a slab's depth down, darker, so it reads as depth.
    const voidAt = (z) => holes.map((v) => pathOf(v.map(([x, y]) => view.project(x, y, z)))).join('');
    const baseFaces = [
      ...(holes.length ? [
        { id: 'void-floor', d: voidAt(-PLINTH), fill: d3.color(palette.plinth).darker(1.2).formatHex() },
      ] : []),
      ...projectFootprint(footprint, view, -PLINTH, 0).map((f) => ({
        id: f.id,
        d: f.rings ? f.rings.map(pathOf).join('') : pathOf(f.pts),
        fill: f.side === 'top' ? palette.plinth : shade('plinth', f, view),
      })),
    ];
    gBase.selectAll('path').data(baseFaces, (f) => f.id).join('path')
      .attr('d', (f) => f.d)
      .attr('fill-rule', 'evenodd')
      .attr('fill', (f) => f.fill)
      .order();

    const floorPts = (poly) => poly.map(([x, y]) => view.project(x, y, 0));
    gFloors.selectAll('path').data(rooms, (r) => r.id).join((enter) => enter.append('path')
      .on('pointerenter', (e, r) => {
        if (svgEl.classList.contains('gesturing')) return;
        hovered = r; drawHover(); showTip(e, r);
      })
      .on('pointermove', (e, r) => {
        if (svgEl.classList.contains('gesturing')) return;
        // A gesture can end with the pointer already inside a room, where no
        // pointerenter will fire, so a move alone must bring hover back.
        if (hovered !== r) { hovered = r; drawHover(); }
        showTip(e, r);
      })
      .on('pointerleave', () => { hovered = null; drawHover(); tip.hide(); })
      .attr('role', 'button').attr('tabindex', '0').attr('aria-label', r => r.name).attr('aria-pressed', 'false')
      .on('click', (e, r) => onSelect?.({ type: 'room', id: r.id }))
      .on('keydown', (e, r) => {
        if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); if (!e.repeat) onSelect?.({ type: 'room', id: r.id }); }
      }))
      .attr('d', (r) => pathOf(floorPts(r.polygon)))
      .attr('class', spaceClass)
      .attr('fill', (r) => spaceFill(r, palette, (a, b, t) => d3.interpolateRgb(a, b)(t)));

    gTiles.selectAll('path.patch').data(plan.floorPatches, (p) => p.id).join('path').attr('class', 'patch')
      .attr('d', (p) => pathOf(floorPts(p.polygon)))
      .attr('fill', palette.floor.tile);
    // Both directions are filled in the opaque line colour and the group is
    // made see-through: filled see-through, the lines would be darker where
    // they cross, which one stroked path never was.
    const cell = sizeGrid(view);
    for (const { area, axis, pattern, rect } of gridPatterns) {
      const [e, f] = axis === 'x'
        ? view.project(area.x0 + TILE / 2, area.y0, GRID_Z)
        : view.project(area.x0, area.y0 + TILE / 2, GRID_Z);
      pattern.attr('patternTransform', `matrix(${cell.a} ${cell.b} ${cell.c} ${cell.d} ${e * PX_PER_M} ${f * PX_PER_M})`);
      rect.attr('fill', palette.tileLine.formatHex());
    }
    gTiles.selectAll('g.grid').data([0]).join('g').attr('class', 'grid')
      .attr('opacity', palette.tileLine.opacity)
      .selectAll('path').data(gridFills, (g) => g.id).join('path')
      .attr('fill', (g) => g.fill)
      .attr('d', ({ box: [xa, xb, ya, yb] }) => pathOf([[xa, ya], [xb, ya], [xb, yb], [xa, yb]].map(([x, y]) => view.project(x, y, GRID_Z))));
  }

  // ---- ground shadow
  // At rest the shadow is a picture of its blur, made once per shape, where a
  // filter would be run again on every redraw and cost more the further the
  // view is zoomed in. While the picture moves, the plain shape stands in.
  let shadowShape = null, shadowPicture = null, shadowShown = null;
  let shadowImage = null, canBlur = null;

  function makeShadowPicture({ d, box }) {
    const pad = 3 * SHADOW_BLUR;
    const left = box[0] - pad, top = box[1] - pad;
    const w = box[2] - box[0] + 2 * pad, h = box[3] - box[1] + 2 * pad;
    let scale = SHADOW_SCALE;
    const size = () => [Math.ceil(w * scale), Math.ceil(h * scale)];
    while (size()[0] * size()[1] > SHADOW_MAX_PIXELS) scale *= 0.9;
    const canvas = document.createElement('canvas');
    [canvas.width, canvas.height] = size();
    const ctx = canvas.getContext('2d');
    ctx.filter = `blur(${SHADOW_BLUR * scale}px)`;
    ctx.setTransform(scale, 0, 0, scale, -left * scale, -top * scale);
    ctx.fillStyle = '#000';
    ctx.fill(new Path2D(d));
    shadowImage ??= gShadow.append('image').attr('preserveAspectRatio', 'none');
    shadowImage.attr('href', canvas.toDataURL())
      .attr('x', left).attr('y', top)
      .attr('width', canvas.width / scale).attr('height', canvas.height / scale);
    shadowPicture = d;
  }

  // Runs on every frame, so it writes only when what is shown changes: a
  // settled picture must not be rewritten.
  function drawShadow(moving) {
    if (palette.shadow) canBlur ??= 'filter' in document.createElement('canvas').getContext('2d');
    const show = !palette.shadow ? 'none' : !canBlur ? 'live' : moving ? 'shape' : 'picture';
    if (show === shadowShown && (show !== 'picture' || shadowPicture === shadowShape.d)) return;
    if (show === 'picture' && shadowPicture !== shadowShape.d) makeShadowPicture(shadowShape);
    gShadow.attr('display', show === 'none' ? 'none' : null);
    // Without a canvas blur the path keeps the live filter, as before.
    gShadow.classed('live-blur', show === 'live');
    if (show !== 'none') {
      gShadow.select('path').attr('display', show === 'picture' ? 'none' : null);
      shadowImage?.attr('display', show === 'picture' ? null : 'none');
    }
    shadowShown = show;
  }

  const growth = (build, delay) => d3.easeCubicOut(Math.max(0, Math.min(1, (build - delay) / 0.22)));

  // ---- frame
  let hovered = null, selectedRoom = null, activeRoom = null;
  let lastView = null;
  const orderItems = createItemOrderer();
  const painted = new WeakMap();
  let lastFaceIds = [];
  // Most parts finish before the stagger ends. Reuse their projection and
  // painted paths while the remaining parts grow, releasing them on a turn.
  let projected = new WeakMap(), projectedAt = null;
  let groundPalette = null, lastLabels = null;
  let lastPeople = null, lastLift = null;
  let hoverAt = {};

  function render(state) {
    const t0 = performance.now();
    const view = makeView({ theta: state.theta, phi: state.phi, cx: W / 2, cy: D / 2 });
    const sameView = projectedAt?.theta === state.theta && projectedAt?.phi === state.phi;
    if (!sameView) {
      projected = new WeakMap();
      projectedAt = { theta: state.theta, phi: state.phi };
    }
    lastView = view;
    activeRoom = roomsById.get(state.activeRoom) ?? null;
    const sinP = Math.sin((state.phi * Math.PI) / 180);
    const cosP = Math.cos((state.phi * Math.PI) / 180);

    if (!sameView || groundPalette !== palette) {
      drawGround(view);
      groundPalette = palette;
    }
    drawShadow(state.moving);

    // Solids
    const { solids, leaves } = wallsFor(state.wallHeight);
    const cutHeight = Math.max(0, Math.min(state.wallHeight, state.cutHeight ?? 0.3));
    let cutWalls = null;
    if (state.cutaway && cutHeight < state.wallHeight) {
      const mode = state.cutawayMode ?? (activeRoom ? 'room' : 'exterior');
      if (mode === 'room' && activeRoom) cutWalls = roomCutaways(activeRoom.polygon, view, state.wallHeight);
      else if (mode === 'exterior') cutWalls = exteriorCutaways(solids, view);
    }
    let active = solids;
    if (state.doors) active = active.concat(leaves);
    if (state.furniture) active = active.concat(furniture);

    const items = [];
    for (const p of active) {
      if (!state.glass && p.mat === 'glass') continue;
      let z0 = p.z0;
      let z1 = p.z1;
      if (p.wallId && cutWalls?.has(p.wallId)) {
        z1 = Math.min(z1, cutHeight);
        if (z0 >= z1) continue;
      }
      const g = growth(state.build, p.delay);
      if (g < 0.002) continue;
      z0 *= g;
      z1 *= g;
      let item = projected.get(p);
      if (!item || item.z0e !== z0 || item.z1e !== z1) {
        const proj = projectPrism(p, view, z0, z1);
        const [, yr] = view.rotate(p.c[0], p.c[1]);
        item = {
          p, poly: p.sortPoly ?? p.poly, kind: p.kind, z0e: z0, z1e: z1, bbox: proj.bbox, faces: proj.faces,
          key: yr * cosP + ((z0 + z1) / 2) * sinP,
        };
        projected.set(p, item);
      }
      items.push(item);
    }
    const ordered = orderItems(items, view);
    const faces = [];
    const hatch = palette.hatch && !state.moving;
    for (const it of ordered) {
      if (it.paintedPalette !== palette || it.paintedHatch !== hatch) {
        it.drawn = [];
        for (const f of it.faces) {
          const d = pathOf(f.pts);
          it.drawn.push({ id: `${it.p.id}:${f.side}`, d, fill: shade(it.p.mat, f, view), mat: it.p.mat, itemId: it.p.itemId,
            deskId: it.p.deskId, deskTarget: Boolean(it.p.deskId && it.p.mat === 'wood' && f.side === 'top'),
            wallId: it.p.wallId, z0: it.z0e, z1: it.z1e });
          // Pencil hatching is a second, line-only path over the coloured face.
          if (hatch && f.side !== 'top' && HATCHED.has(it.p.mat)) {
            const dark = view.screenNormalX(f.nx, f.ny) < 0;
            it.drawn.push({ id: `${it.p.id}:${f.side}:h`, d, fill: `url(#hatch-${dark ? 'dark' : 'light'})`, mat: 'hatch' });
          }
        }
        it.paintedPalette = palette; it.paintedHatch = hatch;
      }
      faces.push(...it.drawn);
    }
    const bound = gSolids.selectAll('path').data(faces, (f) => f.id);
    bound.exit().each(function () { desks.unbind(this); forgetPath(this, painted.get(this)?.itemId); }).remove();
    const paths = bound.enter().append('path').merge(bound);
    paths.each(function (f) {
      const previous = painted.get(this);
      if (previous?.d !== f.d) this.setAttribute('d', f.d);
      const selected = editSelection.has(f.itemId);
      if (previous?.fill !== f.fill || previous?.selected !== selected) this.setAttribute('fill', selected ? selectedFill(f.fill) : f.fill);
      if (previous?.mat !== f.mat || previous?.selected !== selected) {
        this.setAttribute('class', selected ? `${f.mat} item-selected` : f.mat);
      }
      if (previous?.itemId !== f.itemId) {
        forgetPath(this, previous?.itemId);
        if (f.itemId) {
          if (!itemPaths.has(f.itemId)) itemPaths.set(f.itemId, new Set());
          itemPaths.get(f.itemId).add(this);
        }
        if (f.itemId) this.dataset.itemId = f.itemId; else delete this.dataset.itemId;
      }
      f.selected = selected;
      if (f.deskId || previous?.deskId) {
        if (previous?.deskId !== f.deskId || previous?.deskTarget !== f.deskTarget || previous?.mat !== f.mat) desks.bind(this, f);
        else if (previous?.fill !== f.fill) desks.refresh(this, f);
      }
      painted.set(this, f);
    });
    // D3's join orders the DOM, and an explicit order did it a second time.
    // Growth usually keeps the same face order; don't walk thousands of DOM
    // siblings or invalidate paths that already have their final attributes.
    if (faces.length !== lastFaceIds.length || faces.some((f, i) => f.id !== lastFaceIds[i])) {
      orderSiblings(gSolids.node(), paths.nodes());
      lastFaceIds = faces.map((f) => f.id);
    }

    // Labels
    if (!sameView || lastLabels !== state.labels) {
      const roomLabels = state.labels ? rooms : [];
      gLabels.selectAll('text.room').data(roomLabels, (r) => r.id).join('text')
        .attr('class', (r) => `room${isZone(r) ? ' zone' : ''}`)
        .attr('transform', (r) => {
          const [sx, sy] = view.project(r.c[0], r.c[1], 0.05);
          return `translate(${fmt(sx)},${fmt(sy)})`;
        })
        .text((r) => r.name);
      lastLabels = state.labels;
    }
    const showPeople = state.people && state.furniture;
    const lift = 1.2 * growth(state.build, 0.75);
    if (!sameView || lastPeople !== showPeople || lastLift !== lift || peopleMoved) {
      peopleMoved = false;
      const peopleLabels = showPeople ? people : [];
      gLabels.selectAll('g.person').data(peopleLabels, (p, i) => `${p.name}:${i}`).join((enter) => {
        const g = enter.append('g').attr('class', 'person');
        g.append('line');
        g.append('text');
        return g;
      })
        .attr('transform', (p) => {
          const [sx, sy] = view.project(p.x, p.y, lift);
          return `translate(${fmt(sx)},${fmt(sy)})`;
        })
        .attr('opacity', lift > 0.1 ? 1 : 0)
        .call((g) => g.select('line').attr('y2', fmt(lift * Math.cos((state.phi * Math.PI) / 180) * 0.62)))
        .call((g) => g.select('text').text((p) => p.name));
      lastPeople = showPeople; lastLift = lift;
    }

    drawHover();
    drawEdit();
    onStats?.({ prisms: items.length, faces: faces.length, ms: performance.now() - t0 });
  }

  function drawHover() {
    const view = lastView;
    const room = hovered ?? selectedRoom ?? activeRoom;
    if (hoverAt.room === room && hoverAt.theta === view?.theta && hoverAt.phi === view?.phi) return;
    hoverAt = { room, theta: view?.theta, phi: view?.phi };
    const data = room && view ? [room] : [];
    for (const g of [gHoverFill, gOverlay]) {
      g.selectAll('path').data(data, (r) => r.id).join('path')
        .attr('d', (r) => pathOf(r.polygon.map(([x, y]) => view.project(x, y, 0.01))));
    }
  }

  function showTip(e, r) {
    showTooltip(e, r.name, spaceTip(r));
  }

  function showTooltip(e, title, detail) {
    if (svgEl.classList.contains('gesturing')) return;
    tip.show({ clientX: e.clientX, clientY: e.clientY, target: e.target, title, detail });
  }

  // ---- camera
  function size() {
    const { width, height } = svgEl.getBoundingClientRect();
    return [width || 800, height || 600];
  }

  function transformToFit(bounds, pad = 0.9) {
    const [w, h] = size();
    const [[x0, y0], [x1, y1]] = bounds;
    const k = Math.min((w * pad) / (x1 - x0), (h * pad) / (y1 - y0));
    return d3.zoomIdentity.translate(w / 2, h / 2).scale(k).translate(-(x0 + x1) / 2, -(y0 + y1) / 2);
  }

  function screenBounds(pts) {
    const xs = pts.map((p) => p[0] * PX_PER_M);
    const ys = pts.map((p) => p[1] * PX_PER_M);
    return [[Math.min(...xs), Math.min(...ys)], [Math.max(...xs), Math.max(...ys)]];
  }

  function fit(state, duration = 0) {
    const view = makeView({ theta: state.theta, phi: state.phi, cx: W / 2, cy: D / 2 });
    const pts = [];
    for (const [x, y] of [...footprint.flat(2), ...plan.walls.flatMap((w) => [w.from, w.to])]) {
      pts.push(view.project(x, y, -PLINTH), view.project(x, y, state.wallHeight));
    }
    // Settled first, so size never measures a transformed <svg>.
    gesture.flush();
    moveCamera(transformToFit(screenBounds(pts)), duration);
  }

  function moveCamera(transform, duration) {
    if (duration) {
      zoomTarget.transition('camera').duration(duration).ease(d3.easeCubicInOut).call(zoom.transform, transform);
      return;
    }
    instant = true;
    try { zoomTarget.call(zoom.transform, transform); } finally { instant = false; }
  }

  function focusObject(selection, state, duration = 750) {
    const view = makeView({ ...state, cx: W / 2, cy: D / 2 });
    const room = selection?.type === 'room' ? roomsById.get(selection.id) : null;
    const parts = selection?.type === 'desk' ? furniture.filter(p => p.deskId === selection.id) : [];
    const pts = room ? room.polygon.flatMap(([x, y]) => [view.project(x, y, 0), view.project(x, y, state.wallHeight)])
      : parts.flatMap(p => p.poly.flatMap(([x, y]) => [view.project(x, y, p.z0), view.project(x, y, p.z1)]));
    if (!pts.length) return;
    gesture.flush();
    moveCamera(transformToFit(screenBounds(pts), room ? 0.6 : 0.25), duration);
  }

  function setSelection(selection) {
    const before = selectedRoom;
    selectedRoom = selection?.type === 'room' ? roomsById.get(selection.id) : null;
    desks.setSelected(selection?.type === 'desk' ? selection.id : null);
    if (before !== selectedRoom) {
      gFloors.selectAll('path').filter(r => r === before || r === selectedRoom)
        .attr('aria-pressed', r => String(r === selectedRoom));
      drawHover();
    }
  }

  // ---- layout editing
  let editSelection = new Set();
  let lasso = null;
  let peopleMoved = false;

  // setFurniture replaces the items drawn. changed names the items whose
  // shape or place changed (all of them when it is not given), so a drag
  // rebuilds a handful of prisms rather than the floor's thousands.
  function setFurniture(next, changed) {
    const known = new Set(next.map((item, index) => itemKey(item, index)));
    const rebuilt = new Map();
    next.forEach((item, index) => {
      const key = itemKey(item, index);
      const keep = prismsOf.get(key);
      rebuilt.set(key, keep && changed && !changed.has(key) ? keep : prismsFor(item, index, furnitureShape));
    });
    for (const key of prismsOf.keys()) if (!known.has(key)) deskIdOf.delete(key);
    items = next;
    prismsOf = rebuilt;
    furniture = [...rebuilt.values()].flat();
    people = peopleOf(items);
    peopleMoved = true;
  }

  function setEditSelection(ids) {
    const next = new Set(ids);
    const { added, removed } = selectionDelta(editSelection, next);
    // Every frame of a drag re-sends the same selection; nothing to do.
    if (!added.length && !removed.length) return;
    editSelection = next;
    for (const [list, on] of [[added, true], [removed, false]]) {
      for (const id of list) {
        for (const node of itemPaths.get(id) ?? []) {
          const f = node.__data__;
          if (f.selected === on) continue;
          node.setAttribute('class', on ? `${f.mat} item-selected` : f.mat);
          node.setAttribute('fill', on ? selectedFill(f.fill) : f.fill);
          f.selected = on;
        }
      }
    }
    drawEdit();
  }

  // setLasso draws the lasso's path, in screen metres; null removes it.
  function setLasso(points) { lasso = points; drawEdit(); }

  // The selection's floor outlines and the lasso.
  // What drawEdit last drew from. The lasso is one array that grows in place,
  // so its length is recorded beside the reference.
  let editAt = {};
  function drawEdit() {
    const view = lastView;
    if (editAt.selection === editSelection && editAt.furniture === furniture && editAt.lasso === lasso
      && editAt.lassoLength === lasso?.length && editAt.theta === view?.theta && editAt.phi === view?.phi) return;
    editAt = { selection: editSelection, furniture, lasso, lassoLength: lasso?.length, theta: view?.theta, phi: view?.phi };
    const outlines = view ? [...editSelection].flatMap((id) => prismsOf.get(id) ?? [])
      .map((p) => pathOf(p.poly.map(([x, y]) => view.project(x, y, 0.02)))) : [];
    gEdit.selectAll('path.footprint').data(outlines).join('path').attr('class', 'footprint').attr('d', (d) => d);
    const loop = lasso?.length > 1 ? [`${pathOf(lasso)}`] : [];
    gEdit.selectAll('path.lasso').data(loop).join('path').attr('class', 'lasso').attr('d', (d) => d);
  }

  // screenPoint is an event's position in screen metres: what view.project
  // returns, before the zoom transform.
  function screenPoint(event) {
    const [px, py] = d3.pointer(event, root.node());
    return [px / PX_PER_M, py / PX_PER_M];
  }

  // clientPoint is the inverse of screenPoint: where a plan point is in the
  // window, as [clientX, clientY], or null before the first render. It goes
  // through d3's record of the zoom transform rather than the viewport's
  // attribute, so it does not depend on how the picture is moved. The box is
  // the parent's for the same reason: it equals the <svg>'s at rest and is
  // not moved by the gesture layer's transform.
  function clientPoint(x, y, z = 0) {
    if (!lastView) return null;
    const [sx, sy] = lastView.project(x, y, z);
    const t = d3.zoomTransform(svgEl);
    const box = svgEl.parentElement.getBoundingClientRect();
    return [box.left + t.applyX(sx * PX_PER_M), box.top + t.applyY(sy * PX_PER_M)];
  }

  // panFilter decides which pointer events pan and zoom; the editor keeps a
  // plain drag for itself. null restores d3's default.
  function setPanFilter(filter) {
    zoom.filter(onStage(filter ?? defaultPan));
  }

  function refreshPalette() {
    palette = readPalette(styleRoot);
    shadeCache = new Map();
    buildFurniture(palette.shape);
  }

  function destroy() {
    desks.destroy();
    gesture.flush();
    zoomTarget.on('.zoom', null).interrupt('camera');
    svg.on('.selection', null);
    // The <svg> outlives the scene; the next one must not inherit a layer.
    clearLayer();
    svgEl.classList.remove('moving-layer');
    svg.selectAll('*').remove();
    tip.hide();
  }

  return {
    render, fit, refreshPalette, destroy, svg, focusObject, setSelection,
    setFurniture, setEditSelection, setLasso, screenPoint, clientPoint, setPanFilter,
    get view() { return lastView; },
  };
}
