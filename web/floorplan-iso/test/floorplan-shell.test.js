import test from 'node:test';
import assert from 'node:assert/strict';
import { canReviewFloorPlan, visibleFloorRevisions } from '../js/floorplan-shell.js';

test('a stored floor plan uses the actions granted for that plan to show Review', () => {
  const person = { actions: ['floorplans:ApproveFloorPlan', 'floorplans:UploadFloorPlan'] };
  const stored = { generated: true };
  assert.equal(canReviewFloorPlan(person, stored, ['floorplans:GetFloorPlan']), false);
  assert.equal(canReviewFloorPlan(person, stored, ['floorplans:ApproveFloorPlan']), true);
  assert.equal(canReviewFloorPlan(person, stored, undefined), false);
  assert.equal(canReviewFloorPlan(person, { generated: false }), true);
  assert.equal(canReviewFloorPlan({ actions: [] }, { generated: false }), false);
});

test('floor history contains only visible revisions in assignment order', () => {
  const plans = [{ id: 'old' }, { id: 'current' }, { id: 'elsewhere' }];
  const floor = { plans: [
    { id: 'old', assignedAt: '2026-11-01' },
    { id: 'hidden', assignedAt: '2026-12-01' },
    { id: 'current', assignedAt: '2026-11-30' },
  ] };
  assert.deepEqual(visibleFloorRevisions(floor, plans, plans[1]), [plans[1], plans[0]]);
  assert.deepEqual(visibleFloorRevisions(null, plans, plans[2]), [plans[2]]);
});
