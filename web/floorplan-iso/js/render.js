// The scene: what the page talks to. It owns the view, pan and zoom, the
// blocks, the cutaway decision, labels, hover and edit outlines and the
// tooltip, and it draws the floor through the renderer it is given. Everything
// is redrawn from state on each frame, so animations only need to tween
// numbers in the state.

import { makeView } from './projection.js';
import { createDeskState, deskTargets } from './desks.js';
import { createRoomCutaway } from './cutaway.js';
import { EFFECT_FILTERS } from './effects.js';
import {
  wallPrisms, balustradePrisms, furniturePrisms, centroid, polygonArea, floorFootprint,
} from './geometry.js';
import { PLINTH, PX_PER_M, cutSettings, growth } from './frame.js';
import { knownRenderer } from './renderer-choice.js';
import { selectionDelta } from './selection.js';
import { isZone, spaceTip } from './spaces.js';
import { fmt, pathOf } from './svg/path.js';
import { createSvgRenderer } from './svg/renderer.js';
import { mountGlRenderer } from './gl/renderer.js';
import { attachPointer } from './gl/pointer.js';

// Names that lived here before the renderer was split out; tests and tools
// import them from this module.
export { selectionDelta };
export { isZone, spaceClass, spaceFill, spaceTip } from './spaces.js';
export { SELECTED_BRIGHTNESS, SELECTED_SATURATION } from './frame.js';
export { layerTransform, orderSiblings, selectedFill, tileCell } from './svg/renderer.js';

const d3 = globalThis.d3;

// The members of a scene. The page, the layout editor and the browser trials
// use these and nothing else, so the list is the contract a change to
// createScene must keep.
export const SCENE_API = Object.freeze([
  'render', 'fit', 'refreshPalette', 'destroy', 'svg', 'focusObject', 'setSelection',
  'setFurniture', 'setEditSelection', 'setLasso', 'screenPoint', 'setPanFilter', 'view',
  'clientPoint', 'pick', 'renderer', 'debug', 'gpuTimed',
]);

// The members of a renderer: what createScene calls on the object a renderer
// factory returns.
//
//   wallBuildHeight       null when wall blocks are to be built at the current
//                         wall height; a number to have them built once at
//                         that height
//   draw(frame)           draws one frame and returns { prisms, faces }. frame
//                         is { state, view, sameView, palette, walls,
//                         furniture, furnitureByItem, cutWalls, cutHeight };
//                         walls is { solids, leaves }, furniture the flat
//                         block array, furnitureByItem the same blocks as a
//                         Map from item key to that item's blocks in item
//                         order (a renderer that rewrites one item at a time
//                         reads it, and must not change it), cutWalls a Set
//                         of wall ids or null. The first frame has sameView
//                         false
//   setZoom(transform)    follows the d3 zoom transform. It is called on every
//                         zoom event and once more when a gesture settles, and
//                         it owns the viewport group's transform and --zoom-k:
//                         both must match the transform whenever the stage
//                         does not carry the class gesturing
//   setPalette(palette)   takes a newly read palette: once before the first
//                         draw, and on every refreshPalette
//   furnitureChanged(changed)  furniture blocks changed; changed is a Set of
//                         item keys, or undefined for all of them
//   setEditSelection(ids) marks the layout editor's selected items
//   setDeskSelection(id)  marks the selected desk, or none with null
//   setDeskHover(id)      marks the desk the pointer or the keyboard focus
//                         is on, or none with null, for a renderer that
//                         cannot see either for itself
//   setRoomSelection(room)  marks the selected room, or none with null
//   setHoverRoom(room, view)  tints the highlighted room's floor under the
//                         solids, or clears the tint with null
//   pick(clientX, clientY)  returns { itemId, deskId, roomId }, each null
//                         when the point is not over one
//   debug                 an object of test hooks, or null
//   destroy()             removes what it created
//   gpuTimed              true when the renderer reports the graphics card's
//                         time per paint to onGpu; read-only
export const RENDERER_API = Object.freeze([
  'wallBuildHeight', 'draw', 'setZoom', 'setPalette', 'furnitureChanged', 'setEditSelection',
  'setDeskSelection', 'setDeskHover', 'setRoomSelection', 'setHoverRoom', 'pick', 'debug', 'destroy',
  'gpuTimed',
]);

// One factory per name in IMPLEMENTED (renderer-choice.js). Each takes
// { svg, root, plan, footprint, rooms, hooks, itemOfDesk, deskOfItem, onGpu,
// gpuActive } and returns a renderer. itemOfDesk(deskId) is the key of the
// item a desk is, or null; deskOfItem(key) is the desk an item is, or
// undefined. onGpu(ms) takes the graphics card's time per paint while
// gpuActive() is true, from a renderer that can measure it.
const RENDERERS = { svg: createSvgRenderer, webgl: mountGlRenderer };

// Skins are CSS custom properties on the stage (see styles.css and skins.js),
// so the scene reads its colours and knobs from there on every skin change
// and hands them to its renderer.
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
    edge: v('edge'), edgeWidth: num('edge-width', 0.6), edgeOpacity: num('edge-opacity', 0.28),
    floorEdge: v('floor-edge'), tileLine: v('tile-line'),
    // The page theme's colour, not a skin's: highlights are drawn in it.
    accent: v('accent'),
    glassOpacity: num('glass-opacity', 0.38), shadowOpacity: num('shadow-opacity', 0), zoneTint: num('zone-tint', 0.65),
    zone: { meet: v('zone-meet'), work: v('zone-work'), social: v('zone-social'), service: v('zone-service') },
    floor: { wood: v('floor-wood'), tile: v('floor-tile') },
  };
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

export function createScene({
  svg: svgEl, tooltip: tooltipEl, styleRoot, plan, onStats, onSelect, onGesture, onGpu, gpuActive, renderer: rendererName = 'svg',
}) {
  const createRenderer = RENDERERS[knownRenderer(rendererName)];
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
  const rooms = plan.rooms.map((r) => ({ ...r, area: polygonArea(r.polygon), c: r.label ?? centroid(r.polygon) }));
  const roomsById = new Map(rooms.map(r => [r.id, r]));

  let hovered = null, selectedRoom = null, activeRoom = null;
  let lastView = null;

  // The renderer is made before anything is added to the page or listened
  // to, so one that cannot start throws with the page as it was and the
  // caller can make another. The viewport group is handed over detached for
  // the same reason; the renderer's layers go into it first.
  const root = d3.create('svg:g').attr('class', 'viewport');
  // How input on the picture reaches the scene, whoever listens for it: the
  // SVG renderer's own elements, or the pointer listeners further down.
  const hooks = {
    // room is null when the pointer leaves one.
    onRoomHover(room, event) {
      if (!room) { hovered = null; drawHover(); tip.hide(); return; }
      if (svgEl.classList.contains('gesturing')) return;
      if (hovered !== room) { hovered = room; drawHover(); }
      showTip(event, room);
    },
    onRoomSelect(room) { onSelect?.({ type: 'room', id: room.id }); },
    onDeskShow(event, desk, selected) {
      // While the layout editor is open, desks are furniture to move, not
      // desks to book: their review tooltip would only get in the way.
      if (svgEl.classList.contains('editing')) return;
      if (hovered) { hovered = null; drawHover(); }
      showTooltip(event, desk.label, selected ? 'Selected · Click again or Esc to clear' : 'Click to select · Esc clears selection');
    },
    onDeskHide() { tip.hide(); },
    onDeskSelect(desk) { onSelect?.(desk ? { type: 'desk', id: desk.id } : null); },
    onClear() { onSelect?.(null); },
  };
  const renderer = createRenderer({
    svg, root, plan, footprint, rooms, hooks, onGpu, gpuActive,
    // deskIdOf runs from item to desk and is made further down; a desk is
    // marked a few times a second at most, so the walk back is not kept.
    itemOfDesk(deskId) {
      for (const [key, id] of deskIdOf) if (id === deskId) return key;
      return null;
    },
    deskOfItem: (key) => deskIdOf.get(key),
  });
  // Still before the page is touched: a renderer that started and then cannot
  // take the skin is taken down again, so the throw leaves nothing behind.
  try {
    renderer.setPalette(palette);
  } catch (err) {
    renderer.destroy();
    throw err;
  }

  svgEl.appendChild(root.node());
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
  const deskList = deskTargets(plan.furniture);
  const deskByIndex = new Map(deskList.map(desk => [desk.index, desk]));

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

  // The scene keeps the gesture's bookkeeping; what a camera movement writes
  // to the picture is the renderer's, which is told the transform on every
  // zoom event and once more when the gesture settles.
  function onPhase(phase) {
    // The hover handlers and the renderer read this class; it is a marker,
    // not a style hook.
    if (phase === 'start' || phase === 'resume') { svgEl.classList.add('gesturing'); tip.hide(); }
    else if (phase === 'release') svgEl.classList.remove('gesturing');
    else if (phase === 'settle') renderer.setZoom(d3.zoomTransform(zoomTarget.node()));
    onGesture?.(phase);
  }
  const gesture = createGesture({ settleMs: SETTLE_MS, onPhase });

  // An instant fit is followed by a redraw in the same frame (the elevation
  // slider fits on every input event), so it is not a gesture: fit and
  // focusObject flush any gesture before they move the camera this way.
  let instant = false;
  const zoom = d3.zoom().scaleExtent([0.2, 12]).filter(onStage(defaultPan)).on('zoom', (e) => {
    if (!instant) gesture.move();
    renderer.setZoom(e.transform);
  });
  // Only a wheel gesture's end carries a wheel event; a tween's carries none.
  zoom.on('end', (e) => gesture.release(e.sourceEvent?.type === 'wheel'));
  zoomTarget.call(zoom).on('dblclick.zoom', null);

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
  // only the items it changed. Every prism carries its item's id and its key
  // here, which is the id or, for an item without one, its index: a renderer
  // that marks whole items needs one for every item. Desks also carry the
  // desk id the desk highlight uses.
  let items = plan.furniture;
  const deskIdOf = new Map(plan.furniture.map((item, index) => [item.id ?? index, deskByIndex.get(index)?.id]));
  let prismsOf = new Map();
  let furniture = [];
  let furnitureShape = null;
  const itemKey = (item, index) => item.id ?? index;
  function prismsFor(item, index, shape) {
    const key = itemKey(item, index);
    return tag(furniturePrisms(item, shape), {
      kind: 'furniture', delay: 0.42 + 0.38 * distFromEntrance(item.x, item.y),
      deskId: deskIdOf.get(key), itemId: item.id, itemKey: key,
    });
  }
  // Returns whether every block was rebuilt.
  function buildFurniture(shape) {
    if (furnitureShape && furnitureShape.corner === shape.corner && furnitureShape.facets === shape.facets) return false;
    furnitureShape = shape;
    prismsOf = new Map(items.map((item, index) => [itemKey(item, index), prismsFor(item, index, shape)]));
    furniture = [...prismsOf.values()].flat();
    return true;
  }
  buildFurniture(palette.shape);
  const peopleOf = (list) => list.filter((f) => f.label).map((f) => ({ name: f.label, x: f.x, y: f.y }));
  let people = peopleOf(items);

  // ---- pointer and keyboard on a picture without elements
  // The WebGL renderer draws no element a room or a desk could listen on or
  // be focused through. The pointer is answered by asking the renderer what
  // is at its pixel (gl/pointer.js). The keyboard, and what assistive
  // technology is told, need real elements, so each room and each desk that
  // is drawn has a target here: unpainted, deaf to the pointer, there for
  // Tab order, its label and aria-pressed, with the outline it would have
  // as an SVG face so its focus ring and its tooltip land on it.
  let deskState = null;
  let detachPointer = null;
  let drawTargets = null;
  let pressRoom = null;
  if (rendererName === 'webgl') {
    // The stylesheet filters the canvas with the skin's effect by name; the
    // SVG renderer makes these filters itself, with its patterns.
    svg.insert('defs', ':first-child').html(EFFECT_FILTERS);
    const group = root.append('g').attr('class', 'targets').node();
    const target = (label) => {
      const node = svgEl.ownerDocument.createElementNS('http://www.w3.org/2000/svg', 'path');
      node.setAttribute('role', 'button');
      node.setAttribute('tabindex', '0');
      node.setAttribute('aria-label', label);
      node.setAttribute('aria-pressed', 'false');
      return node;
    };
    const roomNodes = new Map();
    const roomOfNode = new Map();
    for (const room of rooms) {
      const node = target(room.name);
      node.dataset.roomId = room.id;
      roomNodes.set(room.id, node);
      roomOfNode.set(node, room);
      group.appendChild(node);
    }
    const deskLabels = new Map(deskList.map((desk) => [desk.id, desk.label]));
    const deskNodes = new Map();
    const paintTarget = (node, id) => {
      const chosen = deskState.selected === id;
      node.classList.toggle('desk-hovered', deskState.hovered === id || deskState.focused === id);
      node.classList.toggle('desk-selected', chosen);
      node.setAttribute('aria-pressed', String(chosen));
    };
    deskState = createDeskState({
      targets: deskList,
      show(event, desk, selected) { hooks.onDeskShow(event, desk, selected); },
      hide() { hooks.onDeskHide(); },
      onSelect(desk) { hooks.onDeskSelect(desk); },
      // The renderer marks one desk as hovered: the one under the pointer,
      // or else the one in focus.
      paint(id) {
        renderer.setDeskHover(deskState.hovered ?? deskState.focused);
        renderer.setDeskSelection(deskState.selected);
        const node = deskNodes.get(id);
        if (node) paintTarget(node, id);
      },
    });
    pressRoom = (before, now) => {
      roomNodes.get(before?.id)?.setAttribute('aria-pressed', 'false');
      roomNodes.get(now?.id)?.setAttribute('aria-pressed', 'true');
    };

    const deskAt = (node) => (node && group.contains(node) ? node.dataset.deskId ?? null : null);
    group.addEventListener('keydown', (event) => {
      if (event.key !== 'Enter' && event.key !== ' ') return;
      const id = deskAt(event.target);
      const room = roomOfNode.get(event.target);
      if (id === null && !room) return;
      event.preventDefault();
      if (event.repeat) return;
      if (id !== null) { deskState.select(id === deskState.selected ? null : id); return; }
      deskState.select(null);
      hooks.onRoomSelect(room);
    });
    group.addEventListener('focusin', (event) => deskState.focus(deskAt(event.target), event));
    group.addEventListener('focusout', (event) => {
      const id = deskAt(event.relatedTarget);
      if (id !== deskState.focused) deskState.focus(id, null);
    });

    // A desk has a target only while it is drawn: furniture shown and the
    // build far enough for its top, the rule the blocks themselves follow
    // (blockSpan in frame.js). A hidden desk must be neither focusable nor
    // marked as selected. Which desks those are is looked at again only
    // when the furniture, its toggle or the build changed, and the outlines
    // are written only once the picture is still: nothing reads them while
    // it moves, and writing thousands of paths would cost the movement its
    // frames.
    let membersAt = {};
    let writtenAt = {};
    let unwritten = false;
    let deskItems = null;
    const woodOf = (key) => prismsOf.get(key)?.find((block) => block.mat === 'wood');
    // As a desk's faces leaving the SVG do: it can no longer be the desk
    // the pointer or the focus is on.
    const release = (id, node) => {
      deskNodes.delete(id);
      node.remove();
      if (deskState.hovered === id) deskState.hover(null, null);
      if (deskState.focused === id) deskState.focus(null, null);
    };
    drawTargets = (state, view) => {
      if (membersAt.furniture !== furniture || membersAt.shown !== state.furniture || membersAt.build !== state.build) {
        if (membersAt.furniture !== furniture) {
          deskItems = [...deskIdOf].filter(([, id]) => id);
          // A desk deleted in the layout editor is in no list to be looked at.
          const kept = new Set(deskItems.map(([, id]) => id));
          for (const [id, node] of deskNodes) if (!kept.has(id)) release(id, node);
        }
        membersAt = { furniture, shown: state.furniture, build: state.build };
        // Backwards, so each new target goes in before the next drawn desk
        // and Tab order stays the plan's order however the build reveals them.
        let next = null;
        for (let i = deskItems.length - 1; i >= 0; i--) {
          const [key, id] = deskItems[i];
          const wood = woodOf(key);
          const drawn = Boolean(state.furniture && wood && growth(state.build, wood.delay) >= 0.002);
          let node = deskNodes.get(id);
          if (drawn && !node) {
            node = target(deskLabels.get(id));
            node.dataset.deskId = id;
            node.setAttribute('data-desk-target', '');
            paintTarget(node, id);
            group.insertBefore(node, next);
            deskNodes.set(id, node);
            unwritten = true;
          } else if (!drawn && node) {
            release(id, node);
          }
          if (drawn) next = node;
        }
      }
      if (state.moving) return;
      const turned = writtenAt.theta !== view.theta || writtenAt.phi !== view.phi;
      if (!turned && !unwritten && writtenAt.furniture === furniture) return;
      writtenAt = { theta: view.theta, phi: view.phi, furniture };
      unwritten = false;
      if (turned) {
        for (const [node, room] of roomOfNode) node.setAttribute('d', pathOf(room.polygon.map(([x, y]) => view.project(x, y, 0))));
      }
      for (const [key, id] of deskItems) {
        const node = deskNodes.get(id);
        const wood = node && woodOf(key);
        if (wood) node.setAttribute('d', pathOf(wood.poly.map(([x, y]) => view.project(x, y, wood.z1))));
      }
    };

    detachPointer = attachPointer({
      svg: svgEl, doc: svgEl.ownerDocument, renderer, deskState, hooks,
      roomOf: (id) => roomsById.get(id),
      // The function the SVG renderer gives its desk highlight.
      paused: () => svgEl.classList.contains('gesturing'),
    });
  }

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

  // ---- frame
  // The angles of the last frame. A renderer may keep what it projected for
  // as long as they hold, and the labels are placed only when they change.
  let projectedAt = null;
  let lastLabels = null;
  let lastPeople = null, lastLift = null;
  let hoverAt = {};

  function render(state) {
    const t0 = performance.now();
    const view = makeView({ theta: state.theta, phi: state.phi, cx: W / 2, cy: D / 2 });
    const sameView = projectedAt?.theta === state.theta && projectedAt?.phi === state.phi;
    if (!sameView) projectedAt = { theta: state.theta, phi: state.phi };
    lastView = view;
    activeRoom = roomsById.get(state.activeRoom) ?? null;

    // exteriorCutaways caches on the identity of walls.solids, so it is given
    // the array wallsFor returned and not a copy.
    const walls = wallsFor(renderer.wallBuildHeight ?? state.wallHeight);
    const { cutHeight, mode } = cutSettings(state, Boolean(activeRoom));
    let cutWalls = null;
    if (mode === 'room') cutWalls = roomCutaways(activeRoom.polygon, view, state.wallHeight);
    else if (mode === 'exterior') cutWalls = exteriorCutaways(walls.solids, view);

    const drawn = renderer.draw({
      state, view, sameView, palette, walls, furniture, furnitureByItem: prismsOf, cutWalls, cutHeight,
    });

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
    drawTargets?.(state, view);
    onStats?.({ prisms: drawn.prisms, faces: drawn.faces, ms: performance.now() - t0 });
  }

  // One cache check for both halves of the highlight, so a hover redraws the
  // renderer's tint and the outline here once.
  function drawHover() {
    const view = lastView;
    const room = hovered ?? selectedRoom ?? activeRoom;
    if (hoverAt.room === room && hoverAt.theta === view?.theta && hoverAt.phi === view?.phi) return;
    hoverAt = { room, theta: view?.theta, phi: view?.phi };
    const shown = room && view ? room : null;
    renderer.setHoverRoom(shown, view);
    gOverlay.selectAll('path').data(shown ? [shown] : [], (r) => r.id).join('path')
      .attr('d', (r) => pathOf(r.polygon.map(([x, y]) => view.project(x, y, 0.01))));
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
    const deskId = selection?.type === 'desk' ? selection.id : null;
    // The desk rules, where they are kept here, tell the renderer themselves.
    if (deskState) deskState.setSelected(deskId);
    else renderer.setDeskSelection(deskId);
    if (before !== selectedRoom) {
      renderer.setRoomSelection(selectedRoom ?? null);
      pressRoom?.(before, selectedRoom);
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
    renderer.furnitureChanged(changed);
  }

  function setEditSelection(ids) {
    const next = new Set(ids);
    const { added, removed } = selectionDelta(editSelection, next);
    // Every frame of a drag re-sends the same selection; nothing to do.
    if (!added.length && !removed.length) return;
    editSelection = next;
    renderer.setEditSelection(next);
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
    // One element however many blocks are selected: with a whole floor
    // selected, a path a block is thousands of elements to restyle on a zoom.
    const outline = view ? [...editSelection].flatMap((id) => prismsOf.get(id) ?? [])
      .map((p) => pathOf(p.poly.map(([x, y]) => view.project(x, y, 0.02)))).join('') : '';
    gEdit.selectAll('path.footprint').data(outline ? [outline] : []).join('path').attr('class', 'footprint').attr('d', (d) => d);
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
    renderer.setPalette(palette);
    if (buildFurniture(palette.shape)) renderer.furnitureChanged(undefined);
  }

  function destroy() {
    // Settled while the renderer can still write the transform.
    gesture.flush();
    zoomTarget.on('.zoom', null).interrupt('camera');
    detachPointer?.();
    renderer.destroy();
    svg.selectAll('*').remove();
    tip.hide();
  }

  return {
    render, fit, refreshPalette, destroy, svg, focusObject, setSelection,
    setFurniture, setEditSelection, setLasso, screenPoint, clientPoint, setPanFilter,
    pick: (clientX, clientY) => renderer.pick(clientX, clientY),
    renderer: rendererName,
    debug: renderer.debug ?? null,
    get view() { return lastView; },
    get gpuTimed() { return renderer.gpuTimed; },
  };
}
