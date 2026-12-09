// The filters and patterns moved between modules when the WebGL renderer came
// to need two of them; what the SVG renderer puts in the page must not have
// changed by a character, or its picture would.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { EFFECT_FILTERS } from '../js/effects.js';
import { SVG_DEFS } from '../js/svg/renderer.js';

// The markup as the SVG renderer held it in one string before the move.
const BEFORE = `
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
    </pattern>`;

test('the SVG renderer\'s defs are unchanged', () => {
  assert.equal(SVG_DEFS, BEFORE);
});

test('the effect filters are the two a skin names', () => {
  assert.ok(SVG_DEFS.startsWith(EFFECT_FILTERS));
  assert.deepEqual([...EFFECT_FILTERS.matchAll(/<filter id="([^"]+)"/g)].map((match) => match[1]), ['sketch', 'glow']);
  // What the stylesheet's --solids-filter values point at.
  assert.ok(!EFFECT_FILTERS.includes('<pattern') && !EFFECT_FILTERS.includes('soft-shadow'));
});
