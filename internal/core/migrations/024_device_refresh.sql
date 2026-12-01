ALTER TABLE device_installations ADD COLUMN family_id text REFERENCES token_families(id);
CREATE UNIQUE INDEX device_installations_family ON device_installations(family_id) WHERE family_id IS NOT NULL;
