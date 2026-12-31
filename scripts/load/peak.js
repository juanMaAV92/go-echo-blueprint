// Peak test: 200 users for 10 s, 3,000 for 20 s, 200 for 10 s. See README.md.
// k6 run -e URL=http://localhost:8080/users/<id> scripts/load/peak.js
import http from 'k6/http';
import exec from 'k6/execution';
import { Counter, Rate, Trend } from 'k6/metrics';

const PHASES = ['before', 'peak', 'after'];
const OUTCOMES = ['ok', 'busy', 'http_500', 'other'];

const counters = {};
const durations = {};
for (const phase of PHASES) {
  durations[phase] = new Trend(`${phase}_ok_ms`, true);
  for (const outcome of OUTCOMES) counters[`${phase}_${outcome}`] = new Counter(`${phase}_${outcome}`);
}
const busyDuration = new Trend('busy_ms', true);
// When, counted from the start of the last phase, a request that ended in error was sent.
const afterErrorSentAt = new Trend('after_error_sent_at_ms', true);

// Requests that ended in anything but 200 or the service's own 503.
const unexpected = new Rate('unexpected');
// Errors among the requests sent once the last phase has had SETTLE_MS to drain the peak's queue,
// and how many there were: a rate with no samples would pass.
const settledErrors = new Rate('after_settled_errors');
const settledRequests = new Counter('after_settled_requests');
const SETTLE_MS = 3000;
const MIN_SETTLED = 100;
// Requests sent and not answered: up by one before each, down by one after it. k6 records nothing
// for a request it interrupts when gracefulStop runs out, so that one stays counted.
const unfinished = new Counter('unfinished');

// gracefulStop lets the requests in flight when a phase ends finish: it is several times the slowest
// legitimate answer (the 2 s admission wait plus the reply).
const phase = (vus, duration, startTime) => ({ executor: 'constant-vus', vus, duration, startTime, gracefulStop: '10s' });

export const options = {
  scenarios: {
    before: phase(200, '10s', '0s'),
    peak: phase(3000, '20s', '10s'),
    after: phase(200, '10s', '30s'),
  },
  summaryTrendStats: ['p(50)', 'p(99)', 'max'],
  // The run exits non-zero when any of these fails.
  thresholds: {
    unexpected: ['rate==0'],
    unfinished: ['count==0'],
    after_settled_requests: [`count>${MIN_SETTLED}`],
    after_settled_errors: ['rate==0'],
    busy_ms: ['p(99)<3000'],
  },
};

// A rejection only counts as such when it is the service's own answer: 503 with code DATABASE_BUSY.
function outcomeOf(response) {
  if (response.status === 200) return 'ok';
  if (response.status === 500) return 'http_500';
  if (response.status === 503 && response.body && response.body.includes('"DATABASE_BUSY"')) return 'busy';
  return 'other';
}

export default function () {
  unfinished.add(1);
  // Wall clock: response.timings.duration leaves out the wait to connect.
  const startedAt = Date.now();
  const response = http.get(__ENV.URL);
  const elapsed = Date.now() - startedAt;
  unfinished.add(-1);
  const name = exec.scenario.name;
  const outcome = outcomeOf(response);
  counters[`${name}_${outcome}`].add(1);
  if (outcome === 'ok') durations[name].add(response.timings.duration);
  if (outcome === 'busy') busyDuration.add(elapsed);
  unexpected.add(outcome === 'http_500' || outcome === 'other');
  if (name === 'after') {
    const sentAt = startedAt - exec.scenario.startTime;
    if (outcome !== 'ok') afterErrorSentAt.add(sentAt);
    if (sentAt >= SETTLE_MS) {
      settledRequests.add(1);
      settledErrors.add(outcome !== 'ok');
    }
  }
}

export function handleSummary(data) {
  const count = (metric) => (data.metrics[metric] ? data.metrics[metric].values.count : 0);
  const stat = (metric, name) => (data.metrics[metric] ? `${data.metrics[metric].values[name].toFixed(0)} ms` : '-');
  const lines = PHASES.map((name) => {
    const [ok, busy, http500, other] = OUTCOMES.map((outcome) => count(`${name}_${outcome}`));
    const total = ok + busy + http500 + other;
    const errors = total ? (((total - ok) / total) * 100).toFixed(2) : '0.00';
    return `${name.padEnd(6)} requests=${total} ok=${ok} busy_503=${busy} http_500=${http500} other=${other} errors=${errors}% ok_p99=${stat(`${name}_ok_ms`, 'p(99)')}`;
  });
  lines.push(`busy_503 p50=${stat('busy_ms', 'p(50)')} p99=${stat('busy_ms', 'p(99)')} max=${stat('busy_ms', 'max')}`);
  if (data.metrics.after_error_sent_at_ms) {
    lines.push(`after: the last request that ended in error was sent ${stat('after_error_sent_at_ms', 'max')} into the phase`);
  }
  const failed = Object.entries(data.metrics)
    .flatMap(([metric, value]) => Object.entries(value.thresholds || {}).map(([rule, result]) => ({ metric, rule, ok: result.ok })))
    .filter((threshold) => !threshold.ok)
    .map((threshold) => `${threshold.metric} ${threshold.rule}`);
  const settled = data.metrics.after_settled_errors;
  lines.push(`after, from ${SETTLE_MS / 1000} s on: requests=${count('after_settled_requests')} errors=${settled ? settled.values.passes : 0}`);
  lines.push(`requests left unanswered: ${count('unfinished')}`);
  lines.push(failed.length ? `THRESHOLDS FAILED: ${failed.join('; ')}` : 'thresholds: all passed');
  return { stdout: `${lines.join('\n')}\n` };
}
