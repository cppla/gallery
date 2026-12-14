// Deterministic scheduling checks against the actual acknowledgment functions.
// Real storage/network recovery flows are covered by test-lifecycle.cjs.
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const source = fs.readFileSync(path.join(__dirname, '../internal/gallery/web/app.js'), 'utf8');
const start = source.indexOf('  const resumeScope =');
const end = source.indexOf('  function uploadInterrupted(q)');
assert.ok(start >= 0 && end > start, 'acknowledgment source boundaries exist');
const fragment = source.slice(start, end);
const settle = () => new Promise(resolve => setImmediate(resolve));
function fixture(onRemove) {
  let now = Date.now(), nextTimer = 0;
  const timers = new Map(), calls = [], storage = Object.create(null), prefix = 'gallery.upload-ack.v1.scope.';
  const state = {fail: false};
  Object.defineProperties(storage, {
    getItem: {value(key) { return this[key] ?? null; }},
    setItem: {value(key, value) { this[key] = String(value); }},
    removeItem: {value(key) { delete this[key]; onRemove?.(key); }},
  });
  const context = {C: {upload_scope: 'scope', resumable_uploads: true}, localStorage: storage,
    Map, Number, Date: {now: () => now}, Promise, AbortController,
    setTimeout(callback, delay) { const id = ++nextTimer; timers.set(id, {callback, delay}); return id; },
    clearTimeout(id) { timers.delete(id); }, can: () => true, toast: () => {}, $: () => ({}),
    api: async (action, {id}) => { assert.equal(action, 'upload_ack'); calls.push(id); if (state.fail) throw Error('Controlled outage'); return {acknowledged: true}; }};
  vm.createContext(context);
  vm.runInContext(fragment + '\nglobalThis.ack = {acknowledgeResume, flushAcknowledgments, pendingAcknowledgments, resumeRecords};', context);
  return {ack: context.ack, storage, prefix, calls, state, expires_at: Math.floor(now / 1000) + 3600,
    acknowledge(id) {
      return this.ack.acknowledgeResume({resumeID:id}, {success:true, completed:true, id, path:"saved.bin", expires_at:this.expires_at});
    },
    advance(ms) { now += ms; },
    timerDelays() { return [...timers.values()].map(timer => timer.delay); },
    async timer(delay) {
      const found = [...timers].find(([, timer]) => timer.delay === delay);
      assert.ok(found, 'expected scheduled timer ' + delay);
      timers.delete(found[0]); now += delay; found[1].callback(); await settle();
    }};
}
async function testResumeAcknowledgments() {
  const checks = [], a = 'a'.repeat(64), b = 'b'.repeat(64);
  let queued, scheduled = false;
  const concurrent = fixture(key => {
    if (key === concurrent.prefix + a && !scheduled) {
      scheduled = true;
      // A second completed request resolves after the last iterator step,
      // before the existing drain's .finally microtask has cleared its lock.
      queueMicrotask(() => { queued = concurrent.acknowledge(b); });
    }
  });
  concurrent.storage.setItem('gallery.resume.v1.scope', JSON.stringify([{id: a, expires_at: concurrent.expires_at}, {id: b, expires_at: concurrent.expires_at}]));
  await concurrent.acknowledge(a);
  await queued;
  await concurrent.timer(0);
  assert.deepEqual(concurrent.calls, [a, b]);
  assert.equal(concurrent.ack.pendingAcknowledgments.size, 0);
  assert.equal(concurrent.ack.resumeRecords().length, 0);
  checks.push('a completion queued in the drain finalizer window receives a subsequent acknowledgment turn');

  const outage = fixture(); outage.state.fail = true;
  await outage.acknowledge(a);
  await outage.acknowledge(b);
  assert.deepEqual(outage.calls, [a]); assert.deepEqual(outage.timerDelays(), [2000]);
  await outage.timer(2000); assert.deepEqual(outage.timerDelays(), [4000]);
  await outage.timer(4000); assert.deepEqual(outage.timerDelays(), []);
  assert.deepEqual(outage.calls, [a, a, a]);
  await outage.ack.flushAcknowledgments(); assert.equal(outage.calls.length, 3);
  outage.advance(60000); outage.state.fail = false;
  await outage.ack.flushAcknowledgments();
  assert.deepEqual(outage.calls, [a, a, a, a, b]);
  assert.equal(outage.ack.pendingAcknowledgments.size, 0); assert.deepEqual(outage.timerDelays(), []);
  checks.push('the finalizer preserves bounded backoff and a later trigger drains retained receipts after cooldown');

  const full = fixture(); full.state.fail = true;
  for (let i = 0; i < 256; i++) full.storage.setItem(full.prefix + i.toString(16).padStart(64, '0'), JSON.stringify({expires_at: full.expires_at}));
  full.storage.setItem('gallery.resume.v1.scope', JSON.stringify([{id: a, expires_at: full.expires_at}]));
  await full.acknowledge(a);
  assert.equal(full.ack.pendingAcknowledgments.size, 256);
  assert.equal(Object.keys(full.storage).filter(key => key.startsWith(full.prefix)).length, 256);
  assert.equal(full.ack.resumeRecords()[0].id, a);
  assert.equal(full.calls.length, 1);
  checks.push('a full acknowledgment queue preserves every pending receipt and the additional resume record');
  return checks;
}
module.exports = {testResumeAcknowledgments};
if (require.main === module) testResumeAcknowledgments().then(checks => checks.forEach(check => console.log('PASS ' + check)))
  .catch(error => {console.error(error); process.exitCode = 1;});
