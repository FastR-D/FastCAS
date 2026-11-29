import { test } from 'node:test';
import assert from 'node:assert/strict';
import { startActivityTracking } from '../dist/activity.js';

function fixture(t) {
  let now = 0, focused = true, callback, current = { identity: 'alice', module: 'portal' };
  const window = new EventTarget(), document = new EventTarget(), events = [];
  document.visibilityState = 'visible'; document.hasFocus = () => focused;
  window.setInterval = cb => { callback = cb; return 1; };
  window.clearInterval = () => { callback = undefined; };
  const restore = [];
  for (const [key, value] of Object.entries({ window, document, performance: { now: () => now } })) {
    const old = Object.getOwnPropertyDescriptor(globalThis, key);
    Object.defineProperty(globalThis, key, { value, configurable: true });
    restore.push(() => old ? Object.defineProperty(globalThis, key, old) : delete globalThis[key]);
  }
  const stop = startActivityTracking({ context: () => current, report: event => events.push(event) });
  t.after(() => { stop(); restore.forEach(fn => fn()); });
  return { events, stop, setContext: value => { current = value; },
    advance: (ms, suspended = false) => {
      if (suspended) { now += ms; callback?.(); return; }
      for (let i = 0; i < ms; i += 1000) { now += Math.min(1000, ms - i); callback?.(); }
    },
    focus: value => { focused = value; window.dispatchEvent(new Event(value ? 'focus' : 'blur')); },
    visibility: value => { document.visibilityState = value; document.dispatchEvent(new Event('visibilitychange')); },
    input: () => window.dispatchEvent(new Event('pointerdown')),
    hide: () => window.dispatchEvent(new Event('pagehide')),
  };
}
const total = f => f.events.reduce((sum, e) => sum + e.value, 0);
test('flushes short foreground visits on blur and does not count background time', t => {
  const f = fixture(t); f.advance(7000); f.focus(false); assert.equal(total(f), 7);
  f.advance(30000); f.focus(true); f.advance(3000); f.hide(); assert.equal(total(f), 10);
});
test('idle time and suspended timers cannot inflate duration', t => {
  const f = fixture(t); f.advance(120000); assert.equal(total(f), 60);
  f.input(); f.advance(3000); f.visibility('hidden'); assert.equal(total(f), 63);
  f.advance(600000, true); f.visibility('visible'); f.advance(600000, true); f.stop(); assert.equal(total(f), 63);
});
test('keeps module attribution and isolates account changes', t => {
  const f = fixture(t); f.advance(4000); f.setContext({ identity: 'alice', module: 'editor', resourceId: 'doc' }); f.advance(1000);
  assert.deepEqual(f.events[0], { module: 'portal', metric_type: 'active_seconds', value: 5 });
  f.advance(3000); f.setContext({ identity: 'bob', module: 'portal' }); f.advance(1000); f.advance(2000); f.stop();
  assert.equal(total(f), 7); assert.equal(f.events[1].module, 'portal');
});
test('anonymous intervals are ignored and cleanup flushes once', t => {
  const f = fixture(t); f.setContext(null); f.advance(30000); assert.equal(total(f), 0);
  f.setContext({ identity: 'alice', module: 'portal' }); f.advance(1000); f.advance(2000); f.stop(); f.stop(); assert.equal(total(f), 2);
});
