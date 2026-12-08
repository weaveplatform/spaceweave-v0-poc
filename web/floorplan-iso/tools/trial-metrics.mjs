// The interaction trial's arithmetic, kept free of the browser so that
// `npm test` proves it: the trial itself needs a real Chrome and is not a CI job.

const FRAME_MEASURES = ['fps', 'p95FrameMs', 'maxFrameMs', 'renderMs'];

// Only pan and zoom depend on the skin enough to be worth a run on each: the
// skins differ in their filters, which cost on camera movement. Every other
// action is measured on `model`, and reports no key for another skin.
export const ACTIONS = [
  { name: 'pan', everySkin: true, measures: FRAME_MEASURES },
  { name: 'zoom', everySkin: true, measures: FRAME_MEASURES },
  { name: 'hover', everySkin: false, measures: FRAME_MEASURES },
  { name: 'wallSlider', everySkin: false, measures: FRAME_MEASURES },
  { name: 'rotate', everySkin: false, measures: FRAME_MEASURES },
  { name: 'build', everySkin: false, measures: FRAME_MEASURES },
  { name: 'editDrag', everySkin: false, measures: FRAME_MEASURES },
  { name: 'selectAll', everySkin: false, measures: ['nextFrameMs'] },
  { name: 'zoomAllSelected', everySkin: false, measures: FRAME_MEASURES },
  { name: 'load', everySkin: false, measures: ['firstPictureMs'] },
];

const SINGLE_SKIN = 'model';

export function metricKeys(skins) {
  return ACTIONS.flatMap(({ name, everySkin, measures }) =>
    (everySkin ? skins : [SINGLE_SKIN]).flatMap((skin) => measures.map((measure) => `${name}.${skin}.${measure}`)));
}

// The same percentile as animation-trial.mjs, so the two trials' numbers can
// be read side by side.
const percentile = (sorted, q) => sorted[Math.floor((sorted.length - 1) * q)];

export function summarise(intervals) {
  if (!intervals.length) return { frames: 0, fps: null, p95FrameMs: null, maxFrameMs: null };
  const sorted = [...intervals].sort((a, b) => a - b);
  // The median, not the mean: one long pause must not read as a slow action,
  // and it has its own measure in maxFrameMs.
  return {
    frames: sorted.length,
    fps: 1000 / percentile(sorted, 0.5),
    p95FrameMs: percentile(sorted, 0.95),
    maxFrameMs: sorted[sorted.length - 1],
  };
}

const SEGMENT = String.raw`(?:\*|[A-Za-z][A-Za-z0-9_-]*)`;
const BUDGET = new RegExp(String.raw`^(${SEGMENT}\.${SEGMENT}\.${SEGMENT})(>=|<=)(\d+(?:\.\d+)?)$`);

export function parseBudget(text) {
  const match = BUDGET.exec(String(text));
  if (!match) {
    throw new Error(`not a budget: "${text}" (expected <action>.<skin>.<measure> then >= or <= then a number, with * for any one segment)`);
  }
  return { pattern: match[1], op: match[2], value: Number(match[3]) };
}

function matches(pattern, key) {
  const want = pattern.split('.');
  const have = key.split('.');
  return want.length === have.length && want.every((segment, i) => segment === '*' || segment === have[i]);
}

export function checkBudgets(metrics, budgets) {
  const rows = [];
  for (const { pattern, op, value: limit } of budgets) {
    const budget = `${pattern}${op}${limit}`;
    const measured = Object.entries(metrics).filter(([key, value]) => matches(pattern, key) && value !== null && value !== undefined);
    // A budget nothing was measured for would otherwise pass by having no
    // row to fail, which is what a misspelt metric would do.
    if (!measured.length) throw new Error(`budget ${budget} matches no measured metric`);
    for (const [metric, value] of measured) {
      rows.push({ budget, metric, value, ok: op === '>=' ? value >= limit : value <= limit });
    }
  }
  return rows;
}

export function compare(metrics, baselineMetrics) {
  return Object.entries(metrics).map(([metric, after]) => {
    const before = baselineMetrics?.[metric] ?? null;
    const change = before === null || after === null || after === undefined ? null : after - before;
    return { metric, before, after: after ?? null, change };
  });
}

const cell = (value) => (value === null || value === undefined ? '' : value.toFixed(1));
// The sign is taken after rounding, so a change too small to show reads as
// 0.0 and not as a gain or a loss.
function signed(value) {
  if (value === null || value === undefined) return '';
  const rounded = Math.round(value * 10) / 10;
  return rounded > 0 ? `+${rounded.toFixed(1)}` : rounded === 0 ? '0.0' : rounded.toFixed(1);
}

export function markdownTable(rows, budgetRows = []) {
  // A metric several budgets match is missed if any of them is.
  const verdict = new Map();
  for (const { metric, ok } of budgetRows) verdict.set(metric, (verdict.get(metric) ?? true) && ok);
  const lines = [
    '| Metric | Before | After | Change | Budget |',
    '| --- | ---: | ---: | ---: | --- |',
    ...rows.map(({ metric, before, after, change }) => {
      const budget = verdict.has(metric) ? (verdict.get(metric) ? 'met' : 'missed') : '';
      return `| ${metric} | ${cell(before)} | ${cell(after)} | ${signed(change)} | ${budget} |`;
    }),
  ];
  return lines.join('\n');
}
