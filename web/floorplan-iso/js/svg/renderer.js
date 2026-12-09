// The SVG renderer: draws the ground and the solids as SVG paths under the
// scene's overlay. It projects the blocks for the frame it is given, orders
// them, and joins the resulting faces to paths. Everything is redrawn from
// the frame, so animations only need to tween numbers in the state.

import { deskTargets, createDeskHighlight } from '../desks.js';
import { EFFECT_FILTERS } from '../effects.js';
import { projectPrism, createItemOrderer, projectFootprint } from '../geometry.js';
import { HATCHED, PLINTH, PX_PER_M, SELECTED_BRIGHTNESS, SELECTED_SATURATION, blockSpan, growth } from '../frame.js';
import { selectionDelta } from '../selection.js';
import { isZone, spaceClass, spaceFill } from '../spaces.js';
import { pathOf } from './path.js';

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

// Everything the SVG renderer's <defs> holds: the two effect filters, the
// ground shadow's blur, and the two pencil hatchings a hatched side face is
// filled with a second time. The patterns' colour comes from the skin's own
// custom property.
export const SVG_DEFS = `${EFFECT_FILTERS}
    <filter id="soft-shadow" x="-20%" y="-20%" width="140%" height="140%">
      <feGaussianBlur stdDeviation="14"/>
    </filter>
    <pattern id="hatch-light" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(55)">
      <line x1="0" y1="0" x2="0" y2="6" style="stroke: var(--edge); stroke-opacity: .35; stroke-width: .7"/>
    </pattern>
    <pattern id="hatch-dark" width="3.5" height="3.5" patternUnits="userSpaceOnUse" patternTransform="rotate(55)">
      <line x1="0" y1="0" x2="0" y2="3.5" style="stroke: var(--edge); stroke-opacity: .55; stroke-width: .8"/>
    </pattern>`;

// A selected face is shown by its colour, not a CSS filter: a filter per path is
// re-run on every redraw and made zoom with everything selected 5x slower. The
// numbers are the filter's (they live in frame.js, where the WebGL renderer
// reads them too), and brightness is applied before saturate (each clamped)
// because the other order paints bright fills differently.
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

// layerTransform is the CSS transform that shows a picture drawn at the zoom
// transform `base` where `current` would draw it. It assumes the element it
// is applied to has transform-origin 0 0, as #stage.moving-layer does.
export function layerTransform(base, current) {
  const r = current.k / base.k;
  return `translate(${current.x - r * base.x}px, ${current.y - r * base.y}px) scale(${r})`;
}

// svg is the d3 selection of the stage and root the scene's viewport group,
// which the scene attaches to the stage once this returns: the six layers
// made here come first in it, under the scene's overlay, outlines and labels.
// rooms are the scene's room records; hooks is how input on the picture
// reaches the scene.
export function createSvgRenderer({ svg, root, plan, footprint, rooms, hooks }) {
  const d3 = globalThis.d3;
  const svgEl = svg.node();
  let palette = null;
  let shadeCache = new Map();

  // Filters and patterns that skins switch on through CSS (--solids-filter) or
  // the hatch flag. Their colours come from the same custom properties.
  const defs = svg.append('defs').html(SVG_DEFS);

  const gShadow = root.append('g').attr('class', 'shadow');
  const gBase = root.append('g').attr('class', 'base');
  const gFloors = root.append('g').attr('class', 'floors');
  const gTiles = root.append('g').attr('class', 'tiles');
  // The hover tint sits under the solids so furniture stays legible; only the
  // outline is drawn on top, by the scene.
  const gHoverFill = root.append('g').attr('class', 'hover-fill');
  const gSolids = root.append('g').attr('class', 'solids');

  const desks = createDeskHighlight({
    container: gSolids.node(), svg: svgEl, targets: deskTargets(plan.furniture),
    show(event, desk, selected) { hooks.onDeskShow(event, desk, selected); },
    hide() { hooks.onDeskHide(); },
    // Hover work waits for the gesture to end; the browser still finds the
    // element under the pointer, so clicks land where they always did.
    paused: () => svgEl.classList.contains('gesturing'),
    onSelect(desk) { hooks.onDeskSelect(desk); },
  });
  svg.on('click.selection', (event) => {
    if (!event.defaultPrevented && !event.target.closest('.floors path,[data-desk-id]')) hooks.onClear();
  });

  // ---- camera
  // applyTransform is the only code that writes the real transform, and base
  // is what it last wrote: the transform the picture is drawn at. Labels keep
  // a constant on-screen size because CSS divides their font size by --zoom-k.
  let base = { x: 0, y: 0, k: 1 };
  let layered = false;
  function applyTransform(t) {
    root.attr('transform', t);
    root.style('--zoom-k', t.k);
    base = { x: t.x, y: t.y, k: t.k };
    // Before the first frame there are no lines to size; drawGround sizes
    // them for base.k when it draws them.
    if (gridK !== null && gridK !== base.k) sizeGrid(gridView);
  }
  function clearLayer() {
    svgEl.style.removeProperty('transform');
    if (!svgEl.getAttribute('style')) svgEl.removeAttribute('style');
    svgEl.classList.remove('moving-layer');
    layered = false;
  }

  // While a gesture runs, nothing inside the SVG is rewritten: the finished
  // picture is moved as one composited layer, and the real transform is
  // written once when the gesture settles. The scene's `gesturing` class is
  // how the two are told apart: it is on the stage for every zoom event of a
  // gesture and off for the settle and for an instant fit, which is followed
  // by a redraw in the same frame and so must write the real transform.
  function setZoom(t) {
    if (svgEl.classList.contains('gesturing')) {
      if (!layered) { svgEl.classList.add('moving-layer'); layered = true; }
      svgEl.style.transform = layerTransform(base, t);
      return;
    }
    applyTransform(t);
    // The picture is now drawn at the new base, so a layer offset left by
    // the gesture would move it twice.
    if (layered) clearLayer();
  }

  const holes = footprint.flatMap((polygon) => polygon.slice(1));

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
  // The zoom level the pattern rects are sized for, and the view they were
  // sized at; null until they are.
  let gridK = null, gridView = null;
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
    gridView = view;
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

  const selectRoom = (r) => hooks.onRoomSelect(r);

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
    // The scene decides what a hover does, and skips it during a gesture. A
    // gesture can end with the pointer already inside a room, where no
    // pointerenter will fire, so a move reports the room as well.
    gFloors.selectAll('path').data(rooms, (r) => r.id).join((enter) => enter.append('path')
      .on('pointerenter', (e, r) => hooks.onRoomHover(r, e))
      .on('pointermove', (e, r) => hooks.onRoomHover(r, e))
      .on('pointerleave', (e) => hooks.onRoomHover(null, e))
      .attr('role', 'button').attr('tabindex', '0').attr('aria-label', (r) => r.name).attr('aria-pressed', 'false')
      .on('click', (e, r) => selectRoom(r))
      .on('keydown', (e, r) => {
        if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); if (!e.repeat) selectRoom(r); }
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
    const tileLine = d3.color(palette.tileLine);
    const cell = sizeGrid(view);
    for (const { area, axis, pattern, rect } of gridPatterns) {
      const [e, f] = axis === 'x'
        ? view.project(area.x0 + TILE / 2, area.y0, GRID_Z)
        : view.project(area.x0, area.y0 + TILE / 2, GRID_Z);
      pattern.attr('patternTransform', `matrix(${cell.a} ${cell.b} ${cell.c} ${cell.d} ${e * PX_PER_M} ${f * PX_PER_M})`);
      rect.attr('fill', tileLine.formatHex());
    }
    gTiles.selectAll('g.grid').data([0]).join('g').attr('class', 'grid')
      .attr('opacity', tileLine.opacity)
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
    const has = palette.shadowOpacity > 0;
    if (has) canBlur ??= 'filter' in document.createElement('canvas').getContext('2d');
    const show = !has ? 'none' : !canBlur ? 'live' : moving ? 'shape' : 'picture';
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

  // ---- frame
  const orderItems = createItemOrderer();
  const painted = new WeakMap();
  let lastFaceIds = [];
  // Most parts finish before the stagger ends. Reuse their projection and
  // painted paths while the remaining parts grow, releasing them on a turn.
  let projected = new WeakMap();
  let groundPalette = null;
  let editSelection = new Set();
  let selectedRoom = null;
  // Item id to the set of its path nodes in gSolids, so a selection change
  // visits only the items it names.
  const itemPaths = new Map();
  const forgetPath = (node, id) => {
    const set = id && itemPaths.get(id);
    if (!set) return;
    set.delete(node);
    if (!set.size) itemPaths.delete(id);
  };

  function draw({ state, view, sameView, walls, furniture, cutWalls, cutHeight }) {
    if (!sameView) projected = new WeakMap();
    const sinP = Math.sin((state.phi * Math.PI) / 180);
    const cosP = Math.cos((state.phi * Math.PI) / 180);

    if (!sameView || groundPalette !== palette) {
      drawGround(view);
      groundPalette = palette;
    }
    drawShadow(state.moving);

    let active = walls.solids;
    if (state.doors) active = active.concat(walls.leaves);
    if (state.furniture) active = active.concat(furniture);

    const items = [];
    for (const p of active) {
      if (!state.glass && p.mat === 'glass') continue;
      const span = blockSpan(p.z0, p.z1, {
        cut: Boolean(p.wallId && cutWalls?.has(p.wallId)), cutHeight, growth: growth(state.build, p.delay),
      });
      if (!span) continue;
      const [z0, z1] = span;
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
    return { prisms: items.length, faces: faces.length };
  }

  function setPalette(next) {
    palette = next;
    shadeCache = new Map();
  }

  function setEditSelection(ids) {
    const next = new Set(ids);
    const { added, removed } = selectionDelta(editSelection, next);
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
  }

  function setRoomSelection(room) {
    const before = selectedRoom;
    selectedRoom = room;
    if (before === room) return;
    gFloors.selectAll('path').filter((r) => r === before || r === room)
      .attr('aria-pressed', (r) => String(r === room));
  }

  function setHoverRoom(room, view) {
    gHoverFill.selectAll('path').data(room ? [room] : [], (r) => r.id).join('path')
      .attr('d', (r) => pathOf(r.polygon.map(([x, y]) => view.project(x, y, 0.01))));
  }

  // What the browser would hit at the point, so it honours paint order and
  // pointer-events exactly as a click does.
  function pick(clientX, clientY) {
    const hit = svgEl.ownerDocument.elementFromPoint(clientX, clientY);
    if (!hit || !svgEl.contains(hit)) return { itemId: null, deskId: null, roomId: null };
    return {
      itemId: hit.closest('[data-item-id]')?.dataset.itemId ?? null,
      deskId: hit.closest('[data-desk-id]')?.dataset.deskId ?? null,
      roomId: hit.closest('.floors path')?.__data__?.id ?? null,
    };
  }

  function destroy() {
    desks.destroy();
    svg.on('.selection', null);
    // The <svg> outlives the renderer; the next one must not inherit a layer.
    clearLayer();
    for (const g of [defs, gShadow, gBase, gFloors, gTiles, gHoverFill, gSolids]) g.remove();
  }

  return {
    wallBuildHeight: null,
    // The browser draws SVG itself, so there are no draw calls to time.
    gpuTimed: false,
    draw, setZoom, setPalette,
    // Every frame reads the furniture blocks it is handed, so there is
    // nothing to bring up to date between frames.
    furnitureChanged() {},
    setEditSelection,
    setDeskSelection(id) { desks.setSelected(id); },
    // The desk highlight above listens to the pointer and the keyboard
    // itself, so nobody has to tell this renderer.
    setDeskHover() {},
    setRoomSelection, setHoverRoom, pick,
    debug: null,
    destroy,
  };
}
