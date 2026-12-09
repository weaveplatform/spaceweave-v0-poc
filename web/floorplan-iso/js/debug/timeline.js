// A rolling record of one measurement over the last minute, kept as fixed
// time buckets so the graph costs the same however many frames arrive. No DOM,
// so the Node tests drive it with made-up clocks.

// 240 buckets of 250 ms is one minute at four points a second: fine enough to
// see a single slow frame as a spike, coarse enough that the graph redraws in
// well under a millisecond.
export const BUCKET_MS = 250;
export const BUCKETS = 240;

// How a bucket folds the readings that land in it. Frame intervals keep the
// worst one, so one long frame shows instead of averaging away; render time
// sums, because several renders in a bucket all cost the page; memory keeps
// the last reading, which is the heap at the end of the bucket.
const FOLD = {
  max: (a, b) => Math.max(a, b),
  sum: (a, b) => a + b,
  last: (_a, b) => b,
};

export function createTimeline({ fold = 'max', bucketMs = BUCKET_MS, buckets = BUCKETS } = {}) {
  const combine = FOLD[fold];
  if (!combine) throw new Error(`unknown fold ${fold}`);
  // values[i] is null for a bucket nothing landed in, so a quiet second is
  // drawn as a gap, not as a zero that looks like a measured value.
  const values = new Array(buckets).fill(null);
  let head = null; // index (in whole buckets since time 0) of the newest bucket

  function advance(index) {
    if (head === null) { head = index; return; }
    if (index <= head) return;
    // Clear every bucket skipped over, at most the whole ring.
    for (let i = head + 1; i <= Math.min(index, head + buckets); i++) values[i % buckets] = null;
    head = index;
  }

  return {
    // Record a reading taken at time t (ms). A reading older than the window,
    // or before the newest bucket, folds into its own bucket if still kept.
    add(t, value) {
      const index = Math.floor(t / bucketMs);
      advance(index);
      if (index <= head - buckets) return;
      const slot = index % buckets;
      values[slot] = values[slot] === null ? value : combine(values[slot], value);
    },
    // Move the window to time t without a reading, so the graph scrolls on
    // while nothing is measured.
    tick(t) { advance(Math.floor(t / bucketMs)); },
    // Oldest first, length `buckets`; null where nothing was recorded.
    series() {
      if (head === null) return values.slice();
      const out = [];
      for (let i = head - buckets + 1; i <= head; i++) out.push(i < 0 ? null : values[((i % buckets) + buckets) % buckets]);
      return out;
    },
  };
}

// summary is what the overlay prints over a graph: the latest bucket, the
// worst and the 95th percentile of the window. p95 uses the nearest-rank
// method over buckets that hold a reading.
export function summary(series) {
  const seen = series.filter((v) => v !== null);
  if (seen.length === 0) return { latest: null, peak: null, p95: null };
  const sorted = [...seen].sort((a, b) => a - b);
  const rank = Math.ceil(0.95 * sorted.length) - 1;
  let latest = null;
  for (let i = series.length - 1; i >= 0; i--) if (series[i] !== null) { latest = series[i]; break; }
  return { latest, peak: sorted[sorted.length - 1], p95: sorted[rank] };
}
