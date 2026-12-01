BEGIN;
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM applications WHERE id = 'agenthost' AND active
    AND config->'redirect_uris' @> '["https://agenthost.fastrd.io/api/auth/fastcas/callback"]') THEN
    RAISE EXCEPTION 'Expected the active AgentHost registration and its primary redirect URI';
  END IF;
END $$;
WITH changed AS (
  UPDATE applications
  SET config = jsonb_set(config, '{redirect_uris}',
    config->'redirect_uris' || '["https://labs.fastrd.io/api/auth/fastcas/callback"]'::jsonb)
  WHERE id = 'agenthost' AND active
    AND NOT config->'redirect_uris' @> '["https://labs.fastrd.io/api/auth/fastcas/callback"]'
  RETURNING id
)
INSERT INTO audit_events(actor, action, target)
SELECT 'fastdeploy', 'add_redirect_uri', id || ' https://labs.fastrd.io/api/auth/fastcas/callback' FROM changed;
COMMIT;
