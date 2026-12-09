import { test } from 'node:test';
import assert from 'node:assert/strict';
import { describeReading, parseEvents, refusal } from '../js/debug/server.js';

const READING = {
  at: '2026-12-09T12:00:01Z',
  memory: { inUse: 158334976, fromSystem: 61000000, forData: 39845888 },
  container: { memoryUsed: 158334976, memoryLimit: 12530483200 },
  cleanup: { runs: 212, lastPauseMs: 0.3 },
  cpu: { percent: 7.4, cores: 10 },
  tasks: 41,
};

const STREAM = [
  'retry: 3000',
  '',
  ': a comment the reader drops',
  'event: reading',
  'id: 1765290000000',
  `data: ${JSON.stringify(READING)}`,
  '',
  'event: end',
  'data: {"reason":"time-limit"}',
  '',
  '',
].join('\n');

test('parseEvents gives the same events at every character split', () => {
  const whole = parseEvents()(STREAM);
  assert.deepEqual(whole, [
    { event: 'reading', data: JSON.stringify(READING) },
    { event: 'end', data: '{"reason":"time-limit"}' },
  ]);
  for (let i = 0; i <= STREAM.length; i++) {
    const parse = parseEvents();
    const events = [...parse(STREAM.slice(0, i)), ...parse(STREAM.slice(i))];
    assert.deepEqual(events, whole, `split at ${i}`);
  }
  // The same stream with CRLF line ends, split between \r and \n.
  const crlf = STREAM.replaceAll('\n', '\r\n');
  for (let i = 0; i <= crlf.length; i++) {
    const parse = parseEvents();
    assert.deepEqual([...parse(crlf.slice(0, i)), ...parse(crlf.slice(i))], whole, `CRLF split at ${i}`);
  }
});

test('describeReading gives each fact text', () => {
  const cases = [
    ['a full reading', READING, 151, 7.4, '151 of 11,950 MB'],
    ['no memory limit', { ...READING, container: { memoryUsed: 158334976, memoryLimit: null } }, 151, 7.4, '151 MB, no limit'],
    ['outside a container', { ...READING, container: undefined }, 151, 7.4, '–'],
    ['no memory in RAM', { ...READING, memory: { ...READING.memory, inUse: null } }, 61000000 / 2 ** 20, 7.4, '151 of 11,950 MB'],
    ['no CPU yet', { ...READING, cpu: { percent: null, cores: 10 } }, 151, null, '151 of 11,950 MB'],
  ];
  for (const [name, reading, memoryMb, cpuPercent, container] of cases) {
    const got = describeReading(reading);
    assert.equal(got.memoryMb, memoryMb, name);
    assert.equal(got.cpuPercent, cpuPercent, name);
    assert.deepEqual(got.facts, [
      ['Container', container],
      ['Data memory', '38 MB'],
      ['Clean-ups', '212 (last 0.3 ms)'],
      ['Tasks', '41'],
    ], name);
  }
  const fine = describeReading({ ...READING, cleanup: { runs: 7, lastPauseMs: 0.090042 } });
  assert.equal(fine.facts[2][1], '7 (last 0.1 ms)', 'a pause to the microsecond shows one decimal');
});

test('refusal explains 401, 403, 429 and others', () => {
  const problem = (slug) => `urn:spaceweave:problem:${slug}`;
  assert.equal(refusal(401, problem('unauthorized')), 'Your session has ended. Sign in again.');
  assert.equal(refusal(403, problem('forbidden')), 'Needs the See runtime diagnostics permission.');
  assert.equal(refusal(429, problem('too-many-streams')), 'Close another overlay or command that is streaming readings.');
  assert.equal(refusal(503, undefined), 'Server readings are unavailable (503).');
});
