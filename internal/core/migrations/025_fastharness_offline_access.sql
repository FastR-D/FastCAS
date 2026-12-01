-- Upgrade the existing public FastHarness client in place.
UPDATE applications
SET config = jsonb_set(
  jsonb_set(config, '{scopes}', CASE WHEN (config->'scopes') ? 'offline_access'
    THEN config->'scopes' ELSE COALESCE(NULLIF(config->'scopes', 'null'::jsonb), '[]'::jsonb) || '["offline_access"]'::jsonb END),
  '{grant_types}', CASE WHEN (config->'grant_types') ? 'refresh_token'
    THEN config->'grant_types' ELSE (config->'grant_types') || '["refresh_token"]'::jsonb END)
WHERE id = 'fastharness' AND config->'public' = 'true'::jsonb
  AND (config->'grant_types') ? 'urn:ietf:params:oauth:grant-type:device_code';
