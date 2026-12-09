// The desk rules without a DOM: what hovering, focusing and selecting a
// desk paints, presents and reports, which must be what createDeskHighlight
// does with elements.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createDeskState, deskTargets } from '../js/desks.js';

const TARGETS = deskTargets([{ type: 'desk' }, { type: 'chair' }, { type: 'desk', label: 'Ada' }]);
const [FIRST, SECOND] = TARGETS;

function setup() {
  const log = [];
  const state = createDeskState({
    targets: TARGETS,
    show: (event, desk, selected) => log.push(['show', event, desk.id, selected]),
    hide: () => log.push(['hide']),
    onSelect: (desk) => log.push(['select', desk?.id ?? null]),
    paint: (id, marks) => log.push(['paint', id, marks]),
  });
  return { state, log, since: () => log.splice(0) };
}

test('hover, focus and selection follow the desk rules', () => {
  const { state, since } = setup();
  assert.deepEqual([FIRST.id, SECOND.id], ['desk-0', 'desk-2']);
  assert.deepEqual([state.hovered, state.focused, state.selected], [null, null, null]);

  // Hovering paints the desk and presents it with the pointer's event.
  state.hover(FIRST.id, 'move-1');
  assert.deepEqual(since(), [['paint', FIRST.id, { over: true, chosen: false }], ['show', 'move-1', FIRST.id, false]]);
  // The same desk again paints nothing and presents the newer event, so the
  // tooltip follows the pointer.
  state.hover(FIRST.id, 'move-2');
  assert.deepEqual(since(), [['show', 'move-2', FIRST.id, false]]);
  // Another desk: both are painted, the one left first.
  state.hover(SECOND.id, 'move-3');
  assert.deepEqual(since(), [
    ['paint', FIRST.id, { over: false, chosen: false }], ['paint', SECOND.id, { over: true, chosen: false }],
    ['show', 'move-3', SECOND.id, false],
  ]);
  assert.equal(state.hovered, SECOND.id);

  // Focus on another desk marks it too, but the hovered desk is presented.
  state.focus(FIRST.id, 'focus-1');
  assert.deepEqual(since(), [['paint', FIRST.id, { over: true, chosen: false }], ['show', 'move-3', SECOND.id, false]]);
  assert.equal(state.focused, FIRST.id);
  // With the pointer gone the focused desk is presented, with its own event.
  state.hover(null, null);
  assert.deepEqual(since(), [['paint', SECOND.id, { over: false, chosen: false }], ['show', 'focus-1', FIRST.id, false]]);

  // Selecting paints, presents again as selected, and reports the desk.
  state.select(FIRST.id);
  assert.deepEqual(since(), [
    ['paint', FIRST.id, { over: true, chosen: true }], ['show', 'focus-1', FIRST.id, true], ['select', FIRST.id],
  ]);
  // The same selection again reports nothing and paints nothing.
  state.select(FIRST.id);
  assert.deepEqual(since(), [['show', 'focus-1', FIRST.id, true]]);
  // Another desk is selected: one desk at most, both painted.
  state.select(SECOND.id);
  assert.deepEqual(since(), [
    ['paint', FIRST.id, { over: true, chosen: false }], ['paint', SECOND.id, { over: false, chosen: true }],
    ['show', 'focus-1', FIRST.id, false], ['select', SECOND.id],
  ]);

  // Focus lost with no event: the desk is unmarked and nothing is presented.
  state.focus(null, null);
  assert.deepEqual(since(), [['paint', FIRST.id, { over: false, chosen: false }], ['hide']]);
  // A desk in focus without an event (focus that moved between desks while
  // leaving) is marked and not presented.
  state.focus(SECOND.id, null);
  assert.deepEqual(since(), [['paint', SECOND.id, { over: true, chosen: true }], ['hide']]);
  state.focus(null, null);
  since();

  // The page's own selection is taken without being reported back to it.
  state.setSelected(FIRST.id);
  assert.deepEqual(since(), [
    ['paint', SECOND.id, { over: false, chosen: false }], ['paint', FIRST.id, { over: false, chosen: true }], ['hide'],
  ]);
  assert.equal(state.selected, FIRST.id);
  // Clearing reports no desk.
  state.select(null);
  assert.deepEqual(since(), [['paint', FIRST.id, { over: false, chosen: false }], ['hide'], ['select', null]]);
  // Clearing what is clear reports nothing.
  state.select(null);
  state.hover(null, null);
  assert.deepEqual(since(), [['hide'], ['hide']]);
  assert.deepEqual([state.hovered, state.focused, state.selected], [null, null, null]);
});

test('a desk state without a select listener still selects', () => {
  const painted = [];
  const state = createDeskState({ targets: TARGETS, show() {}, hide() {}, paint: (id) => painted.push(id) });
  state.select(SECOND.id);
  assert.equal(state.selected, SECOND.id);
  assert.deepEqual(painted, [SECOND.id]);
});
