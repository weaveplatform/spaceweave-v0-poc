// The layout editor on the page: pointer, keyboard, palette and toolbar,
// over the model in model.js and the scene's edit hooks in render.js.
//
// While it is open a plain drag belongs to the editor: on an item it moves
// the selection, on the floor it draws a lasso. Panning moves to Space-drag,
// the middle button and the wheel or trackpad; zooming is unchanged.

import { createEditModel, outlineOf, PALETTE } from './model.js';
import { createLasso, lassoHits } from './lasso.js';
import { ApiError } from '../api.js';

// DRAG_START is how far (screen px) a press travels before it is a drag
// rather than a click, so a slightly shaky click still selects.
const DRAG_START = 4;
// NUDGE and NUDGE_FAR are the arrow keys' steps, without and with Shift.
const NUDGE = 0.05;
const NUDGE_FAR = 0.5;

const isMac = /Mac|iPhone|iPad/.test(globalThis.navigator?.platform ?? '');
const mod = (event) => (isMac ? event.metaKey : event.ctrlKey);

/**
 * @param {object} o
 * @param {object} o.scene     the scene from createScene
 * @param {object} o.plan      the loaded plan, its items with ids
 * @param {object} o.entry     its catalogue entry (id, updatedAt, editDraft)
 * @param {object} o.api       createApi()
 * @param {() => void} o.invalidate   redraw on the next frame
 * @param {() => () => void} [o.beginMotion]   marks the picture as moving until the returned function is called
 * @param {(how: 'closed'|'published'|'discarded') => void} o.onClose
 */
export async function openEditor({ scene, plan, entry, api, invalidate, beginMotion, onClose }) {
  const $ = (id) => document.getElementById(id);
  const bar = $('edit-bar');
  const svg = scene.svg.node();
  const status = $('edit-status');

  // Resume a saved draft: its furniture, and the version it began from.
  let furniture = plan.furniture;
  let basedOn = entry.updatedAt;
  if (entry.editDraft) {
    const saved = await api.artifact(entry.id, 'edit');
    furniture = saved.furniture;
    basedOn = saved.basedOn;
  }
  const model = createEditModel(furniture, outlineOf(plan));
  let draftOnServer = Boolean(entry.editDraft);

  const say = (text, isError = false) => {
    status.textContent = text;
    status.classList.toggle('error', isError);
  };

  // ---- drawing what the model says
  function sync(changed) {
    if (changed !== null) {
      scene.setFurniture(model.items, changed instanceof Set ? changed : undefined);
      // A change that worked makes an earlier refusal stale.
      if (status.classList.contains('error')) say('');
    }
    const selection = model.selection;
    scene.setEditSelection(selection);
    const n = selection.size;
    $('edit-count').textContent = n ? `${n} selected` : 'Nothing selected';
    $('edit-undo').disabled = !model.canUndo;
    $('edit-redo').disabled = !model.canRedo;
    $('edit-delete').disabled = !n;
    $('edit-duplicate').disabled = !n;
    $('edit-rotate-cw').disabled = !n;
    $('edit-rotate-ccw').disabled = !n;
    $('edit-save').disabled = !model.dirty;
    bar.dataset.dirty = String(model.dirty);
    // A change of selection alone is fully drawn by setEditSelection.
    if (changed !== null) invalidate();
  }
  const stopListening = model.onChange(sync);
  if (furniture !== plan.furniture) scene.setFurniture(model.items);

  // ---- pointer
  // Space held turns a drag back into a pan.
  let space = false;
  scene.setPanFilter((event) => event.type === 'wheel' || event.button === 1 || (space && !event.button));

  let press = null; // what the pointer went down on, until it comes up
  const pointerAt = (event) => scene.screenPoint(event);

  function onPointerDown(event) {
    if (event.button !== 0 || space) return;
    const view = scene.view;
    if (!view?.canUnproject) {
      say('Tilt the view up to edit: the floor is seen too edge-on to point at.', true);
      return;
    }
    const id = event.target.closest?.('[data-item-id]')?.dataset.itemId ?? null;
    press = { id, x: event.clientX, y: event.clientY, at: pointerAt(event), alt: event.altKey, dragging: false, move: null };
    if (id) {
      if (!event.altKey && !model.selection.has(id)) model.select([id]);
    } else {
      press.lasso = createLasso();
      press.lasso.add(press.at);
    }
    svg.setPointerCapture?.(event.pointerId);
    event.preventDefault();
  }

  let frame = 0;
  let latest = null;
  function onPointerMove(event) {
    if (!press) return;
    if (!press.dragging && Math.hypot(event.clientX - press.x, event.clientY - press.y) < DRAG_START) return;
    if (!press.dragging) {
      press.dragging = true;
      press.endMotion = beginMotion?.();
      if (press.id) {
        // Alt-drag copies: the selection, with what was pressed, is
        // duplicated in place and the copies are what moves.
        let ids = model.selection.has(press.id) ? model.selection : new Set([press.id]);
        if (press.alt) ids = new Set(model.duplicate([...ids], [0, 0]));
        press.move = model.startMove(ids);
      }
    }
    latest = event;
    if (!frame) frame = requestAnimationFrame(applyMove);
  }

  function applyMove() {
    frame = 0;
    const event = latest;
    if (!press || !event) return;
    const at = pointerAt(event);
    if (press.move) {
      const [dx, dy] = scene.view.unprojectDelta(at[0] - press.at[0], at[1] - press.at[1]);
      press.move.to(dx, dy, { free: event.shiftKey });
    } else if (press.lasso) {
      press.lasso.add(at);
      scene.setLasso(press.lasso.points);
    }
  }

  function onPointerUp(event) {
    if (!press) return;
    if (frame) { cancelAnimationFrame(frame); frame = 0; applyMove(); }
    const p = press;
    press = null;
    if (p.move) p.move.end();
    else if (p.lasso) {
      scene.setLasso(null);
      if (p.dragging && p.lasso.closed) model.select(lassoHits(p.lasso.points, model.items, scene.view), { add: event.altKey || event.shiftKey });
      else if (!event.altKey) model.clear();
    } else if (p.id && !p.dragging) {
      if (p.alt) model.toggle(p.id);
      else model.select([p.id]);
    }
    p.endMotion?.();
  }

  function onPointerCancel() {
    if (!press) return;
    press.move?.cancel();
    scene.setLasso(null);
    press.endMotion?.();
    press = null;
  }

  // Clicks would otherwise reach the desk highlight and room selection,
  // which are the review's, not the editor's.
  const swallowClick = (event) => { event.stopImmediatePropagation(); event.preventDefault(); };

  // ---- keyboard
  function onKeyDown(event) {
    if (event.target.closest?.('input, textarea, select, dialog')) return;
    if (event.key === ' ') { space = true; svg.classList.add('panning'); event.preventDefault(); return; }
    const step = event.shiftKey ? NUDGE_FAR : NUDGE;
    const arrows = { ArrowLeft: [-step, 0], ArrowRight: [step, 0], ArrowUp: [0, -step], ArrowDown: [0, step] };
    let handled = true;
    if (event.key === 'Delete' || event.key === 'Backspace') model.remove();
    else if (mod(event) && event.key.toLowerCase() === 'z') { if (event.shiftKey) model.redo(); else model.undo(); }
    else if (mod(event) && event.key.toLowerCase() === 'y') model.redo();
    else if (mod(event) && event.key.toLowerCase() === 'd') model.duplicate();
    else if (mod(event) && event.key.toLowerCase() === 'a') model.selectAll();
    else if (!mod(event) && !event.altKey && event.key.toLowerCase() === 'r' && model.selection.size) turn(event.shiftKey ? -1 : 1);
    else if (arrows[event.key] && model.selection.size) {
      // An arrow moves along the floor axis nearest its direction on
      // screen, whichever way the floor is turned, so nudges stay on the grid.
      const [sx, sy] = arrows[event.key];
      const [dx, dy] = scene.view.unprojectDelta(sx, sy);
      if (Math.abs(dx) >= Math.abs(dy)) model.nudge(Math.sign(dx) * step, 0);
      else model.nudge(0, Math.sign(dy) * step);
    } else if (event.key === 'Escape') {
      if (model.selection.size) model.clear(); else close();
    } else handled = false;
    if (handled) { event.preventDefault(); event.stopPropagation(); }
  }
  function onKeyUp(event) {
    if (event.key === ' ') { space = false; svg.classList.remove('panning'); }
  }

  function turn(quarters) {
    if (!model.rotate(model.selection, quarters)) say('There is no room to turn that here; move it away from the wall first.', true);
  }

  // ---- palette: press a type and release over the floor to place it, or
  // click it to place one in the middle of the view.
  const palette = $('edit-palette');
  palette.replaceChildren(...PALETTE.map(({ type, label }) => {
    const button = document.createElement('button');
    button.type = 'button';
    button.textContent = label;
    button.dataset.type = type;
    button.title = `Drag onto the floor, or click to place a ${label.toLowerCase()} in the middle of the view`;
    return button;
  }));
  let carrying = null;
  function onPaletteDown(event) {
    const button = event.target.closest('button[data-type]');
    if (!button || event.button !== 0) return;
    carrying = { type: button.dataset.type, x: event.clientX, y: event.clientY };
    button.setPointerCapture?.(event.pointerId);
    document.body.classList.add('placing');
  }
  function onPaletteUp(event) {
    if (!carrying) return;
    const { type, x, y } = carrying;
    carrying = null;
    document.body.classList.remove('placing');
    const moved = Math.hypot(event.clientX - x, event.clientY - y) >= DRAG_START;
    let point = event;
    if (!moved) {
      const box = svg.getBoundingClientRect();
      point = { clientX: box.left + box.width / 2, clientY: box.top + box.height / 2 };
    } else if (!svg.contains(document.elementFromPoint(event.clientX, event.clientY))) return;
    const view = scene.view;
    if (!view?.canUnproject) return;
    const [sx, sy] = scene.screenPoint(point);
    const [px, py] = view.unproject(sx, sy, 0);
    if (!model.add(type, px, py)) say('That spot is outside the floor.', true);
  }

  // ---- saving
  async function save(publish) {
    const furniture = model.toFurniture();
    try {
      if (publish) {
        await api.publishEdit(entry.id, basedOn, furniture);
        model.markSaved();
        close('published');
        return;
      }
      await api.saveEdit(entry.id, basedOn, furniture);
      draftOnServer = true;
      model.markSaved();
      say('Draft saved. It stays private to the review until you save final.');
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        say('This floor has changed since you began editing. Reload it to edit again.', true);
      } else say(err.message, true);
    }
  }
  const confirmFinal = $('edit-final-confirm');
  const handlers = {
    'edit-undo': () => model.undo(),
    'edit-redo': () => model.redo(),
    'edit-delete': () => model.remove(),
    'edit-duplicate': () => model.duplicate(),
    'edit-rotate-cw': () => turn(1),
    'edit-rotate-ccw': () => turn(-1),
    'edit-save': () => save(false),
    'edit-final': () => { confirmFinal.hidden = false; },
    'edit-final-cancel': () => { confirmFinal.hidden = true; },
    'edit-final-go': () => { confirmFinal.hidden = true; save(true); },
    'edit-discard': async () => {
      try {
        if (draftOnServer) await api.discardEdit(entry.id);
        model.markSaved();
        close('discarded');
      } catch (err) { say(err.message, true); }
    },
    'edit-close': () => {
      if (model.dirty) {
        say('You have unsaved changes: save a draft, or discard them.', true);
        return;
      }
      close('closed');
    },
  };
  function onBarClick(event) {
    const button = event.target.closest('button[id]');
    handlers[button?.id]?.();
  }

  function beforeUnload(event) {
    if (!model.dirty) return;
    event.preventDefault();
    event.returnValue = '';
  }

  // ---- open and close
  const listeners = [
    [svg, 'pointerdown', onPointerDown], [svg, 'pointermove', onPointerMove], [svg, 'pointerup', onPointerUp],
    [svg, 'pointercancel', onPointerCancel], [svg, 'click', swallowClick, true],
    [document, 'keydown', onKeyDown, true], [document, 'keyup', onKeyUp],
    [palette, 'pointerdown', onPaletteDown], [palette, 'pointerup', onPaletteUp],
    [bar, 'click', onBarClick], [window, 'beforeunload', beforeUnload],
  ];
  for (const [target, type, fn, capture] of listeners) target.addEventListener(type, fn, capture);
  bar.hidden = false;
  confirmFinal.hidden = true;
  const stage = svg.parentElement;
  const measure = () => stage.style.setProperty('--edit-bar-h', `${bar.offsetHeight + 4}px`);
  const resized = new ResizeObserver(measure);
  resized.observe(bar);
  measure();
  svg.classList.add('editing');
  document.body.classList.add('layout-editing');
  say(entry.editDraft ? 'Resumed your saved draft.' : 'Click, Option-click or lasso to select; drag to move.');
  sync(undefined);

  let closed = false;
  function close(how = 'closed') {
    if (closed) return;
    closed = true;
    press?.endMotion?.();
    for (const [target, type, fn, capture] of listeners) target.removeEventListener(type, fn, capture);
    stopListening();
    if (frame) cancelAnimationFrame(frame);
    scene.setPanFilter(null);
    scene.setLasso(null);
    scene.setEditSelection([]);
    svg.classList.remove('editing', 'panning');
    document.body.classList.remove('layout-editing', 'placing');
    bar.hidden = true;
    resized.disconnect();
    onClose(how);
  }

  return {
    get dirty() { return model.dirty; },
    // A copy, so a reader cannot change what is selected.
    get selection() { return [...model.selection]; },
    close,
  };
}
