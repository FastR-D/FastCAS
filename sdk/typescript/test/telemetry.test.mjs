import test from 'node:test';
import assert from 'node:assert/strict';
import { FastCAS } from '../dist/server.js';

test('telemetry uses confidential Basic Auth and preserves retry keys', async () => {
  let calls = 0, fail = false, aggregation;
  const events = [{ idempotency_key: 'retry-key', subject: 'user', module: 'reader', metric_type: 'papers_read', value: 4, metadata: { source: 'sdk' } }];
  const config = { issuer: 'https://cas.example', clientId: 'app:id', clientSecret: 'secret:with spaces', redirectUri: 'https://app.example/callback', fetch: async (url, options) => {
    calls++;
    assert.equal(options.headers.authorization, 'Basic ' + Buffer.from('app%3Aid:secret%3Awith%20spaces').toString('base64'));
    assert.equal(options.redirect, 'error');
    if (fail) return Response.json({ code: 'invalid_activity', message: 'bad event' }, { status: 400 });
    if (String(url).endsWith('/telemetry/events')) {
      assert.equal(options.method, 'POST');
      assert.deepEqual(JSON.parse(options.body), { events });
      assert.equal(options.headers['X-FastCAS-Activity-Aggregation'], aggregation);
      return Response.json({ accepted: 1, duplicates: 0 });
    }
    assert.equal(String(url), config.issuer + '/api/v1/telemetry/status');
    assert.equal(options.method, 'GET');
    return Response.json({ client_id: config.clientId, last_sync_at: null, events_24h: 1, total_events: 2 });
  }};
  const store = { put: async () => {}, take: async () => undefined };
  const sdk = new FastCAS(config, store);
  assert.deepEqual(await sdk.syncActivity(events), { accepted: 1, duplicates: 0 });
  aggregation = 'daily';
  assert.deepEqual(await sdk.incrementActivity(events), { accepted: 1, duplicates: 0 });
  assert.equal((await sdk.telemetryStatus()).total_events, 2);
  fail = true;
  await assert.rejects(sdk.syncActivity(events), { code: 'invalid_activity', status: 400 });
  await assert.rejects(sdk.telemetryStatus(), { code: 'invalid_activity', status: 400 });
  const publicSDK = new FastCAS({ ...config, clientSecret: undefined }, store), before = calls;
  await assert.rejects(publicSDK.syncActivity(events), { code: 'confidential_client_required' });
  await assert.rejects(publicSDK.telemetryStatus(), { code: 'confidential_client_required' });
  assert.equal(calls, before);
});
