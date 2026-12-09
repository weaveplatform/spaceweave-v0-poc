// The two lists are the seam between the page, the scene and its renderers.
// A member is added to a list and to this test together, or not at all.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { RENDERER_API, SCENE_API } from '../js/render.js';

test('the scene and renderer contracts list their members', () => {
  assert.deepEqual([...SCENE_API], [
    'render', 'fit', 'refreshPalette', 'destroy', 'svg', 'focusObject', 'setSelection',
    'setFurniture', 'setEditSelection', 'setLasso', 'screenPoint', 'setPanFilter', 'view',
    'clientPoint', 'pick', 'renderer', 'debug', 'gpuTimed',
  ]);
  assert.equal(SCENE_API.length, 18);
  assert.deepEqual([...RENDERER_API], [
    'wallBuildHeight', 'draw', 'setZoom', 'setPalette', 'furnitureChanged', 'setEditSelection',
    'setDeskSelection', 'setDeskHover', 'setRoomSelection', 'setHoverRoom', 'pick', 'debug', 'destroy',
    'gpuTimed',
  ]);
  assert.equal(RENDERER_API.length, 14);
  assert.ok(Object.isFrozen(SCENE_API) && Object.isFrozen(RENDERER_API));
});
