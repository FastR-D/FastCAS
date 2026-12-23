-- One random login key per identity. Only the SHA-256 hash and a short display
-- hint are stored; the plaintext key is shown once when it is created or reset.
CREATE TABLE login_keys (
 identity_id text PRIMARY KEY REFERENCES identities(id),
 token_hash text NOT NULL UNIQUE,
 key_hint text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 last_used_at timestamptz,
 revoked_at timestamptz
);
