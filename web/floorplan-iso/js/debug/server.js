// The performance overlay's Server section, without the DOM: reading the
// runtime resources stream and turning each reading into the figures and
// texts the overlay shows. Node tests drive it with made-up streams.

// One MB is 1,048,576 bytes, the unit the overlay's JavaScript heap uses and
// the one container tools report, so the Container figure can be checked
// against them by eye.
const MB = 2 ** 20;
const mb = (bytes) => bytes / MB;
const wholeMb = (bytes) => Math.round(mb(bytes)).toLocaleString('en-GB');

/**
 * A server-sent events reader for text that arrives in arbitrary chunks.
 * Returns a function that takes the next decoded chunk and gives back the
 * events it completed, as { event, data } with data as text. A line or an
 * event cut by a chunk boundary is kept for the next call. retry:, id: and
 * comment lines are dropped: the overlay sets its own retry delay, and a
 * reconnect starts a fresh stream rather than resuming one.
 */
export function parseEvents() {
  let buffer = '';
  let event = '';
  let data = [];
  return (text) => {
    buffer += text;
    const out = [];
    for (;;) {
      const m = /\r\n|\n|\r/.exec(buffer);
      if (!m) break;
      // A lone \r at the end may be the first half of \r\n; wait for more.
      if (m[0] === '\r' && m.index === buffer.length - 1) break;
      const line = buffer.slice(0, m.index);
      buffer = buffer.slice(m.index + m[0].length);
      if (line === '') {
        // An event with no data line is not dispatched, as in a browser.
        if (data.length) out.push({ event: event || 'message', data: data.join('\n') });
        event = ''; data = [];
        continue;
      }
      if (line.startsWith(':')) continue;
      const colon = line.indexOf(':');
      const field = colon === -1 ? line : line.slice(0, colon);
      let value = colon === -1 ? '' : line.slice(colon + 1);
      if (value.startsWith(' ')) value = value.slice(1);
      if (field === 'event') event = value;
      else if (field === 'data') data.push(value);
    }
    return out;
  };
}

/**
 * The graph's two values and the fact list for one reading. Memory is the
 * memory in RAM, or what the process took from the system where the server
 * cannot tell; CPU stays null (a gap in the graph) until it has two samples.
 */
export function describeReading(r) {
  const inUse = r.memory.inUse ?? r.memory.fromSystem;
  let container = '–';
  if (r.container) {
    container = r.container.memoryLimit === null
      ? `${wholeMb(r.container.memoryUsed)} MB, no limit`
      : `${wholeMb(r.container.memoryUsed)} of ${wholeMb(r.container.memoryLimit)} MB`;
  }
  return {
    memoryMb: mb(inUse),
    cpuPercent: r.cpu.percent,
    facts: [
      ['Container', container],
      ['Data memory', `${wholeMb(r.memory.forData)} MB`],
      // The pause arrives to the microsecond (0.090042); one decimal, like
      // the overlay's other times.
      ['Clean-ups', `${r.cleanup.runs} (last ${r.cleanup.lastPauseMs.toFixed(1)} ms)`],
      ['Tasks', String(r.tasks)],
    ],
  };
}

/**
 * What the overlay says when the server refuses the stream. type is the
 * problem's type URN, unused for now and kept so a slug can get its own
 * message later without changing the callers.
 */
export function refusal(status, type) {
  switch (status) {
    case 401: return 'Your session has ended. Sign in again.';
    case 403: return 'Needs the See runtime diagnostics permission.';
    case 429: return 'Close another overlay or command that is streaming readings.';
    default: return `Server readings are unavailable (${status}).`;
  }
}
