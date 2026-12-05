-- 054: the cloud AI connection (spec 2026-12-04-form-spam-filter §6.1).
-- ai_connection holds one row (id 1) once AI was ever connected or
-- disconnected: the grant's refresh token (NULL when not connected), the
-- issuer, instance name and public client it belongs to, the cloud
-- account that granted it, and generation, which every install and
-- disconnect moves so a write prepared against an older one lands nowhere.
-- grant_id is the cloud's id of the grant (the grant claim of its last
-- access token), which a console sign-in's handoff compares with the
-- cloud's live one. redeeming_until is the lease on redeeming a handoff:
-- one at a time, across processes, until it expires.
-- broken_at set: the cloud refused the grant, AI stays off until a
-- reconnect. ai_connect_attempts: one Connect started in the console,
-- single use, until expires_at; its PKCE verifier, the caller (sub), the
-- issuer and client it was started for, the connection's generation then,
-- and the console page to return to.
CREATE TABLE ai_connection (
  id            INTEGER PRIMARY KEY CHECK (id = 1),
  generation    INTEGER NOT NULL,
  issuer        TEXT NOT NULL DEFAULT '',
  instance      TEXT NOT NULL DEFAULT '',
  client_id     TEXT NOT NULL DEFAULT '',
  account       TEXT NOT NULL DEFAULT '',
  refresh_token TEXT,
  grant_id      TEXT NOT NULL DEFAULT '',
  redeeming_until TEXT,
  connected_at  TEXT,
  refreshed_at  TEXT,
  broken_at     TEXT,
  last_error    TEXT NOT NULL DEFAULT ''
);
CREATE TABLE ai_connect_attempts (
  state      TEXT PRIMARY KEY,
  verifier   TEXT NOT NULL,
  sub        TEXT NOT NULL,
  issuer     TEXT NOT NULL,
  client_id  TEXT NOT NULL,
  generation INTEGER NOT NULL,
  return_to  TEXT NOT NULL,
  expires_at TEXT NOT NULL
);
