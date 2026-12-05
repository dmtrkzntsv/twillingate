-- 054: the cloud AI connection (spec 2026-12-04-form-spam-filter §6.1).
-- ai_connection holds one row (id 1) once a handoff was ever redeemed or
-- leased: the grant's refresh token (NULL when not connected), the
-- issuer, instance name and the cloud's AI client it belongs to, the
-- cloud account it is attributed to (the owner who signed in), and
-- generation, which every install moves so a write prepared against an
-- older one lands nowhere.
-- grant_id is the cloud's id of the grant (the grant claim of its last
-- access token), which a console sign-in's handoff compares with the
-- cloud's live one. redeeming_until is the lease on redeeming a handoff:
-- one at a time, across processes, until it expires.
-- broken_at set: the cloud refused the grant, AI stays off until the
-- owner's next console sign-in hands a new one over.
CREATE TABLE ai_connection (
  id              INTEGER PRIMARY KEY CHECK (id = 1),
  generation      INTEGER NOT NULL,
  issuer          TEXT NOT NULL DEFAULT '',
  instance        TEXT NOT NULL DEFAULT '',
  client_id       TEXT NOT NULL DEFAULT '',
  account         TEXT NOT NULL DEFAULT '',
  refresh_token   TEXT,
  grant_id        TEXT NOT NULL DEFAULT '',
  redeeming_until TEXT,
  connected_at    TEXT,
  refreshed_at    TEXT,
  broken_at       TEXT,
  last_error      TEXT NOT NULL DEFAULT ''
);
