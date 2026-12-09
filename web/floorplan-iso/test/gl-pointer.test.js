// The pointer listeners of the WebGL picture, with stand-ins for the <svg>,
// the document and the renderer: when a pick is made, and what each answer
// does to the desk rules and the scene's hooks.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createDeskState, deskTargets } from '../js/desks.js';
import { attachPointer } from '../js/gl/pointer.js';

const NOTHING = { itemId: null, deskId: null, roomId: null };
const DESK = { itemId: 'f-1', deskId: 'desk-0', roomId: null };
const OTHER_DESK = { itemId: 'f-3', deskId: 'desk-2', roomId: null };
const CHAIR = { itemId: 'f-2', deskId: null, roomId: null };
const ROOM = { itemId: null, deskId: null, roomId: 'hall' };
const HALL = { id: 'hall', name: 'Hall' };

// Something that is listened to, and can be told an event happened.
function listened(extra = {}) {
  const listeners = new Map();
  return {
    ...extra,
    addEventListener(type, handler) { listeners.set(type, [...(listeners.get(type) ?? []), handler]); },
    removeEventListener(type, handler) { listeners.set(type, (listeners.get(type) ?? []).filter((h) => h !== handler)); },
    send(type, event = {}) { for (const handler of listeners.get(type) ?? []) handler({ type, ...event }); },
    count: () => [...listeners.values()].reduce((n, list) => n + list.length, 0),
  };
}

function setup() {
  const log = [];
  let under = NOTHING;
  let paused = false;
  let dialog = null;
  const frames = [];
  // The desk's focus target, as the scene makes it.
  const focusTarget = {
    dataset: { deskId: 'desk-0' }, hasAttribute: (name) => name === 'data-desk-target',
    focus() { log.push(['focus-target']); doc.activeElement = focusTarget; },
    blur() { log.push(['blur-target']); doc.activeElement = null; },
  };
  const svg = listened({
    dataset: {},
    querySelectorAll: (selector) => (selector === '[data-desk-target]' ? [focusTarget] : []),
    contains: (node) => node === focusTarget,
  });
  const doc = listened({ activeElement: null, querySelector: (selector) => (selector === 'dialog[open]' ? dialog : null) });
  const picks = [];
  const renderer = { pick(x, y) { picks.push([x, y]); return under; } };
  const deskState = createDeskState({
    targets: deskTargets([{ type: 'desk' }, { type: 'chair' }, { type: 'desk' }]),
    show: (event, desk, selected) => log.push(['show', desk.id, selected]),
    hide: () => log.push(['hide']),
    onSelect: (desk) => log.push(['desk-selected', desk?.id ?? null]),
    paint() {},
  });
  const hooks = {
    onRoomHover: (room) => log.push(['room-hover', room?.id ?? null]),
    onRoomSelect: (room) => log.push(['room-selected', room.id]),
    onClear: () => log.push(['clear']),
  };
  const detach = attachPointer({
    svg, doc, renderer, deskState, hooks,
    roomOf: (id) => (id === HALL.id ? HALL : undefined),
    paused: () => paused,
    frame: (callback) => frames.push(callback),
  });
  return {
    svg, doc, deskState, picks, frames, detach, log,
    since: () => log.splice(0),
    put: (answer) => { under = answer; },
    pause: (on) => { paused = on; },
    openDialog: (on) => { dialog = on ? {} : null; },
    move: (x, y, buttons = 0) => svg.send('pointermove', { clientX: x, clientY: y, buttons }),
    click: (x, y, extra = {}) => svg.send('click', { clientX: x, clientY: y, defaultPrevented: false, ...extra }),
    // Runs the animation frame that was asked for, if one was.
    frame: () => { for (const callback of frames.splice(0)) callback(); },
  };
}

test('moves pick once a frame, hover pauses during a gesture and clicks do not', () => {
  const t = setup();

  // Three moves, one frame, one pick, at the last position.
  t.put(DESK);
  t.move(10, 10);
  t.move(20, 20);
  t.move(30, 40);
  assert.equal(t.frames.length, 1, 'one frame asked for');
  assert.equal(t.picks.length, 0, 'no pick inside a move handler');
  t.frame();
  assert.deepEqual(t.picks, [[30, 40]]);
  assert.equal(t.deskState.hovered, 'desk-0');
  assert.equal(t.svg.dataset.over, 'desk');
  // A frame with no move since picks nothing.
  t.frame();
  assert.equal(t.picks.length, 1);

  // A press is not a hover.
  t.move(31, 41, 1);
  t.frame();
  assert.equal(t.picks.length, 1, 'no pick with a button down');
  // A button that goes down after a move was kept drops that move too.
  t.move(32, 42);
  t.move(33, 43, 1);
  t.frame();
  assert.equal(t.picks.length, 1);

  // Nor is hover work done while a gesture is in progress.
  t.pause(true);
  t.move(34, 44);
  t.frame();
  assert.equal(t.picks.length, 1, 'no pick while paused');
  assert.equal(t.deskState.hovered, 'desk-0', 'what was hovered stays until the pointer leaves');

  // A click is picked at once, paused or not, and selects the desk under it.
  t.since();
  t.click(35, 45);
  assert.deepEqual(t.picks.at(-1), [35, 45]);
  assert.equal(t.picks.length, 2);
  assert.equal(t.frames.length, 0, 'a click does not wait for a frame');
  assert.equal(t.deskState.selected, 'desk-0');
  assert.ok(t.since().some(([what, id]) => what === 'desk-selected' && id === 'desk-0'));
  // A click on the selected desk clears it.
  t.click(35, 45);
  assert.equal(t.deskState.selected, null);
  assert.ok(t.since().some(([what, id]) => what === 'desk-selected' && id === null));
  assert.equal(t.picks.length, 3);
  t.pause(false);

  // Escape clears the selection and the hover, but not under an open dialog.
  t.click(35, 45);
  assert.equal(t.deskState.selected, 'desk-0');
  t.openDialog(true);
  t.doc.send('keydown', { key: 'Escape', defaultPrevented: false });
  assert.equal(t.deskState.selected, 'desk-0', 'Escape belongs to the dialog');
  assert.equal(t.deskState.hovered, 'desk-0');
  t.openDialog(false);
  t.doc.send('keydown', { key: 'Enter', defaultPrevented: false });
  t.doc.send('keydown', { key: 'Escape', defaultPrevented: true });
  assert.equal(t.deskState.selected, 'desk-0', 'another key, or an Escape already used, changes nothing');
  t.doc.send('keydown', { key: 'Escape', defaultPrevented: false });
  assert.equal(t.deskState.selected, null);
  assert.equal(t.deskState.hovered, null);
  assert.equal(t.picks.length, 4, 'a key picks nothing');
});

test('a hover tells the desk rules and the scene what is under the pointer', () => {
  const t = setup();
  const hover = (answer) => { t.put(answer); t.move(5, 5); t.frame(); return t.since(); };

  // A room: the scene is told on every processed move, for its tooltip.
  assert.deepEqual(hover(ROOM), [['room-hover', 'hall']]);
  assert.equal(t.svg.dataset.over, 'room');
  assert.deepEqual(hover(ROOM), [['room-hover', 'hall']]);
  // On to a desk: the room is left first, so the desk's tooltip is the one
  // left showing, and then not again on later moves over the desk.
  assert.deepEqual(hover(DESK), [['room-hover', null], ['show', 'desk-0', false]]);
  assert.equal(t.svg.dataset.over, 'desk');
  assert.deepEqual(hover(DESK), [['show', 'desk-0', false]]);
  assert.deepEqual(hover(OTHER_DESK), [['show', 'desk-2', false]]);
  // Back to the room: the desk is left (which hides its tooltip) before the
  // room is reported (which shows the room's).
  assert.deepEqual(hover(ROOM), [['hide'], ['room-hover', 'hall']]);
  assert.equal(t.deskState.hovered, null);
  // An item that is not a desk, then nothing at all.
  assert.deepEqual(hover(CHAIR), [['room-hover', null]]);
  assert.equal(t.svg.dataset.over, 'item');
  assert.deepEqual(hover(NOTHING), []);
  assert.equal('over' in t.svg.dataset, false);
  // A room the scene does not know is nothing.
  assert.deepEqual(hover({ ...ROOM, roomId: 'gone' }), []);
  assert.equal('over' in t.svg.dataset, false);

  // Leaving clears both, paused or not, and a move kept for the next frame
  // is dropped with it.
  hover(DESK);
  t.pause(true);
  t.move(6, 6);
  t.svg.send('pointerleave', { clientX: 0, clientY: 0 });
  assert.deepEqual(t.since(), [['hide']]);
  assert.equal(t.deskState.hovered, null);
  assert.equal('over' in t.svg.dataset, false);
  t.pause(false);
  const picks = t.picks.length;
  t.frame();
  assert.equal(t.picks.length, picks);
  hover(ROOM);
  t.svg.send('pointerleave', { clientX: 0, clientY: 0 });
  assert.deepEqual(t.since(), [['room-hover', null]]);
});

test('a click selects a room, a desk or nothing, as on the SVG', () => {
  const t = setup();
  // A desk: selected, and its focus target focused for the keyboard.
  t.put(DESK);
  t.click(1, 1);
  assert.deepEqual(t.since(), [['hide'], ['desk-selected', 'desk-0'], ['focus-target']]);
  // A room: the desk selection is cleared first, then the room reported.
  t.put(ROOM);
  t.click(1, 1);
  assert.deepEqual(t.since(), [['blur-target'], ['hide'], ['desk-selected', null], ['room-selected', 'hall']]);
  // Neither: the selection is cleared.
  t.put(CHAIR);
  t.click(1, 1);
  assert.deepEqual(t.since(), [['hide'], ['clear']]);
  t.put(NOTHING);
  t.click(1, 1);
  assert.deepEqual(t.since(), [['hide'], ['clear']]);
  // A click something else has already used (the end of a pan, the layout
  // editor's) is not picked at all.
  const picks = t.picks.length;
  t.put(DESK);
  t.click(1, 1, { defaultPrevented: true });
  assert.equal(t.picks.length, picks);
  assert.deepEqual(t.since(), []);
});

test('detaching removes every listener and a waiting frame does nothing', () => {
  const t = setup();
  assert.equal(t.svg.count(), 3);
  assert.equal(t.doc.count(), 1);
  t.put(ROOM);
  t.move(1, 1);
  t.frame();
  assert.equal(t.svg.dataset.over, 'room');
  t.move(2, 2);
  t.detach();
  assert.equal(t.svg.count() + t.doc.count(), 0);
  assert.equal('over' in t.svg.dataset, false);
  const picks = t.picks.length;
  t.frame();
  assert.equal(t.picks.length, picks);
});
