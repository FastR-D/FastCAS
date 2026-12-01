import asyncio
import base64
import json
import unittest
import httpx
from fastcas import AsyncFastCAS, Configuration, FastCAS, FastCASError


class TelemetryTests(unittest.TestCase):
    def test_sync_and_async_helpers(self):
        events = [dict(idempotency_key="retry-key", subject="user", metric_type="papers_read", value=4)]
        calls = []
        fail = False

        def respond(request):
            calls.append(request)
            self.assertEqual(request.headers["Authorization"], "Basic " + base64.b64encode(b"app%3Aid:secret%3Awith%20spaces").decode())
            if fail:
                return httpx.Response(400, json=dict(code="invalid_activity", message="bad event"))
            if request.url.path == "/api/v1/telemetry/events":
                self.assertEqual(request.method, "POST")
                self.assertEqual(json.loads(request.content), dict(events=events))
                return httpx.Response(200, json=dict(accepted=1, duplicates=0))
            self.assertEqual(request.url.path, "/api/v1/telemetry/status")
            self.assertEqual(request.method, "GET")
            return httpx.Response(200, json=dict(client_id="app:id", last_sync_at=None, events_24h=1, total_events=2))

        config = Configuration("https://cas.example", "app:id", "https://app.example/callback", "secret:with spaces")
        with httpx.Client(transport=httpx.MockTransport(respond)) as http:
            sdk = FastCAS(config, None, http=http)
            self.assertEqual(sdk.sync_activity(events), dict(accepted=1, duplicates=0))
            self.assertNotIn("X-FastCAS-Activity-Aggregation", calls[-1].headers)
            self.assertEqual(sdk.increment_activity(events), dict(accepted=1, duplicates=0))
            self.assertEqual(calls[-1].headers["X-FastCAS-Activity-Aggregation"], "daily")
            self.assertEqual(sdk.telemetry_status()["total_events"], 2)
            async_sdk = AsyncFastCAS(config, None, http=http)

            async def exercise():
                self.assertEqual(await async_sdk.sync_activity(events), dict(accepted=1, duplicates=0))
                self.assertEqual(await async_sdk.increment_activity(events), dict(accepted=1, duplicates=0))
                self.assertEqual(calls[-1].headers["X-FastCAS-Activity-Aggregation"], "daily")
                self.assertIsNone((await async_sdk.telemetry_status())["last_sync_at"])
            asyncio.run(exercise())
            fail = True
            for method, args in ((sdk.sync_activity, (events,)), (sdk.telemetry_status, ())):
                with self.assertRaises(FastCASError) as error:
                    method(*args)
                self.assertEqual(error.exception.code, "invalid_activity")
            with self.assertRaises(FastCASError):
                asyncio.run(async_sdk.sync_activity(events))
            before = len(calls)
            public = FastCAS(Configuration(config.issuer, config.client_id, config.redirect_uri), None, http=http)
            with self.assertRaises(FastCASError):
                public.sync_activity(events)
            with self.assertRaises(FastCASError):
                public.telemetry_status()
            self.assertEqual(len(calls), before)
