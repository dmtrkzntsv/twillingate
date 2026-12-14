-- The v1 schema in one migration: what v0's 54 migrations left. It keeps
-- version 54, so a database v0.29 migrated has nothing pending; the
-- migrator refuses an older v0 database (migrate.go). Column order is
-- v0.29's, which TestBaselineMatchesV0 holds it to. The next schema change
-- is 055.

CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);

CREATE TABLE audit_log (
    ts      TEXT NOT NULL DEFAULT (datetime('now')),
    actor   TEXT NOT NULL,
    action  TEXT NOT NULL,
    subject TEXT NOT NULL,
    detail  TEXT NOT NULL DEFAULT ''
);

CREATE TABLE projects (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    name            TEXT NOT NULL,
    allowed_origins TEXT NOT NULL DEFAULT '[]',
    created_at      TEXT NOT NULL DEFAULT (datetime('now')),
    archived_at     TEXT,
    sort_key        TEXT NOT NULL DEFAULT ''
);

CREATE TABLE ingest_keys (
    key         TEXT PRIMARY KEY,
    project_id  INTEGER NOT NULL REFERENCES projects(id),
    label       TEXT NOT NULL,
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    disabled_at TEXT,
    UNIQUE (project_id, label)
);

CREATE TABLE components (
    name           TEXT PRIMARY KEY,
    description    TEXT NOT NULL,
    accepts        TEXT NOT NULL,  -- JSON array of source type names
    inputs         TEXT NOT NULL,  -- JSON {open, columns}
    props          TEXT NOT NULL,  -- JSON schema
    default_width  INTEGER NOT NULL,
    default_height INTEGER NOT NULL
);

CREATE TABLE dashboards (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    owner           TEXT NOT NULL,  -- 'system' | 'user'
    title           TEXT NOT NULL,
    sort_key        TEXT NOT NULL,
    last_project_id INTEGER,
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    archived_at     TEXT,
    group_id        INTEGER NOT NULL DEFAULT 0,
    sidebar         INTEGER NOT NULL DEFAULT 1,
    project_tab     INTEGER NOT NULL DEFAULT 0,
    selectors       TEXT NOT NULL DEFAULT '[]'
);

CREATE TABLE widgets (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    dashboard_id INTEGER NOT NULL REFERENCES dashboards(id) ON DELETE CASCADE,
    component    TEXT REFERENCES components(name) ON DELETE SET NULL,
    sort_key     TEXT NOT NULL,
    width        INTEGER NOT NULL,
    height       INTEGER NOT NULL,
    name         TEXT NOT NULL,
    title        TEXT NOT NULL DEFAULT '',
    props        TEXT NOT NULL DEFAULT '{}',
    source_type  TEXT NOT NULL,
    source       TEXT NOT NULL,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    updated_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    archived_at  TEXT
);

CREATE TABLE reporting_migrations (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    hash       TEXT NOT NULL,
    version    TEXT NOT NULL,
    applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE usage_history (
    key         TEXT    NOT NULL,
    project_id  INTEGER NOT NULL DEFAULT 0,
    measured_at TEXT    NOT NULL,
    value       INTEGER NOT NULL,
    PRIMARY KEY (key, project_id, measured_at)
) WITHOUT ROWID;

CREATE TABLE dashboard_groups (
    group_id INTEGER PRIMARY KEY,
    title    TEXT NOT NULL
);

CREATE TABLE project_tabs (
    project_id   INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    dashboard_id INTEGER NOT NULL REFERENCES dashboards(id) ON DELETE CASCADE,
    sort_key     TEXT NOT NULL,
    PRIMARY KEY (project_id, dashboard_id)
);

CREATE TABLE forms (
    project_id        INTEGER NOT NULL,
    name              TEXT    NOT NULL,
    purpose           TEXT    NOT NULL DEFAULT '',
    return_url        TEXT    NOT NULL DEFAULT '',
    fields            TEXT    NOT NULL DEFAULT '[]',
    status            TEXT    NOT NULL DEFAULT 'draft',
    expected_fields   TEXT,
    created_at        TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    draft_until       TEXT,
    approved_at       TEXT,
    closes_at         TEXT,
    last_submitted_at TEXT,
    archived_at       TEXT,
    seen_at           TEXT,
    sort_key          TEXT    NOT NULL DEFAULT '',
    notify            INTEGER NOT NULL DEFAULT 0,
    draft_announced   INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (project_id, name)
) WITHOUT ROWID;

CREATE TABLE submissions (
    project_id         INTEGER NOT NULL,
    id                 TEXT    NOT NULL,
    form               TEXT    NOT NULL,
    received_at        TEXT    NOT NULL,
    fields             TEXT    NOT NULL,
    attribution        TEXT,
    pending_event      TEXT,
    pending_write      INTEGER,
    pending_connection TEXT,
    unlogged_event     TEXT,
    archived_at        TEXT,
    spam_at            TEXT,
    spam_by            TEXT,
    spam_score         REAL,
    spam_check         TEXT,
    spam_claimed_at    TEXT,
    held_notice        INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (project_id, id)
);

CREATE TABLE rules (
    project_id INTEGER NOT NULL REFERENCES projects(id),
    kind       TEXT    NOT NULL CHECK (kind IN ('event', 'attribute')),
    family     TEXT    NOT NULL,
    name       TEXT    NOT NULL,
    action     TEXT    NOT NULL CHECK (action IN ('rename', 'block')),
    to_name    TEXT,
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    PRIMARY KEY (project_id, kind, family, name),
    CHECK ((action = 'rename') = (to_name IS NOT NULL)),
    CHECK ((kind = 'event' AND family IN ('product', 'measures'))
        OR (kind = 'attribute' AND family = 'event'))
) WITHOUT ROWID;

CREATE TABLE monitors (
    project_id         INTEGER NOT NULL REFERENCES projects(id),
    origin             TEXT    NOT NULL,
    enabled            INTEGER NOT NULL DEFAULT 0,
    cert_expires_at    TEXT    NOT NULL DEFAULT '',
    cert_issuer        TEXT    NOT NULL DEFAULT '',
    cert_valid         INTEGER NOT NULL DEFAULT 0,
    cert_error         TEXT    NOT NULL DEFAULT '',
    cert_checked_at    TEXT    NOT NULL DEFAULT '',
    redirects          INTEGER NOT NULL DEFAULT 0,
    check_requested_at TEXT    NOT NULL DEFAULT '',
    check_finished_at  TEXT    NOT NULL DEFAULT '',
    last_checked_at    TEXT    NOT NULL DEFAULT '',
    last_up            INTEGER NOT NULL DEFAULT 0,
    last_status        INTEGER NOT NULL DEFAULT 0,
    last_reason        TEXT    NOT NULL DEFAULT '',
    last_error         TEXT    NOT NULL DEFAULT '',
    last_ms            INTEGER NOT NULL DEFAULT 0,
    updated_at         TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    expect             TEXT    NOT NULL DEFAULT '{}',
    PRIMARY KEY (project_id, origin)
) WITHOUT ROWID;

CREATE TABLE monitor_domains (
    project_id INTEGER NOT NULL REFERENCES projects(id),
    domain     TEXT    NOT NULL,
    expires_at TEXT    NOT NULL DEFAULT '',
    checked_at TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (project_id, domain)
) WITHOUT ROWID;

CREATE TABLE widget_shares (
    id              TEXT PRIMARY KEY,
    widget_id       INTEGER REFERENCES widgets(id) ON DELETE SET NULL,
    project_id      INTEGER REFERENCES projects(id),
    range_from      TEXT NOT NULL,
    range_to        TEXT NOT NULL,
    title           TEXT NOT NULL,
    project_name    TEXT,
    caption_project INTEGER NOT NULL DEFAULT 1,
    caption_range   INTEGER NOT NULL DEFAULT 1,
    image           BLOB NOT NULL,
    image_2x        BLOB NOT NULL,
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    archive_at      TEXT,
    archived_at     TEXT,
    selection       TEXT NOT NULL DEFAULT '',
    CHECK ((project_id IS NULL) = (project_name IS NULL)),
    CHECK (project_id IS NOT NULL OR caption_project = 0)
);

CREATE TABLE notifications (
    id              INTEGER PRIMARY KEY,
    type            TEXT    NOT NULL,
    project_id      INTEGER REFERENCES projects(id),
    subject         TEXT    NOT NULL DEFAULT '',
    fields          TEXT    NOT NULL DEFAULT '{}',
    created_at      TEXT    NOT NULL,
    archived_at     TEXT,
    delivery        TEXT    NOT NULL DEFAULT 'pending',
    delivery_error  TEXT    NOT NULL DEFAULT '',
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TEXT
);

CREATE TABLE notify_states (
    project_id INTEGER NOT NULL REFERENCES projects(id),
    kind       TEXT    NOT NULL,
    subject    TEXT    NOT NULL,
    data       TEXT    NOT NULL DEFAULT '{}',
    PRIMARY KEY (project_id, kind, subject)
) WITHOUT ROWID;

CREATE TABLE form_bursts (
    project_id   INTEGER NOT NULL REFERENCES projects(id),
    form         TEXT    NOT NULL,
    window_start TEXT    NOT NULL,
    pending      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (project_id, form)
) WITHOUT ROWID;

CREATE TABLE alerts (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id         INTEGER NOT NULL REFERENCES projects(id),
    name               TEXT    NOT NULL,
    definition         TEXT    NOT NULL,
    paused             INTEGER NOT NULL DEFAULT 0,
    snoozed_until      TEXT    NOT NULL DEFAULT '',
    revision           INTEGER NOT NULL DEFAULT 1,
    state              TEXT    NOT NULL DEFAULT 'pending',
    reason             TEXT    NOT NULL DEFAULT '',
    last_value         REAL,
    last_evaluated_at  TEXT    NOT NULL DEFAULT '',
    last_day           TEXT    NOT NULL DEFAULT '',
    fails              INTEGER NOT NULL DEFAULT 0,
    retry_at           TEXT    NOT NULL DEFAULT '',
    check_requested_at TEXT    NOT NULL DEFAULT '',
    created_at         TEXT    NOT NULL,
    updated_at         TEXT    NOT NULL,
    archived_at        TEXT
);

CREATE TABLE alert_evaluations (
    id       INTEGER PRIMARY KEY,
    alert_id INTEGER NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
    at       TEXT    NOT NULL,
    day_from TEXT    NOT NULL DEFAULT '',
    day_to   TEXT    NOT NULL DEFAULT '',
    value    REAL,
    compare  REAL,
    volume   REAL,
    outcome  TEXT    NOT NULL,
    error    TEXT    NOT NULL DEFAULT ''
);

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
    refreshed_at    TEXT,
    broken_at       TEXT,
    last_error      TEXT NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX dashboards_order ON dashboards (owner, sort_key);
CREATE INDEX dashboards_group ON dashboards (group_id);
CREATE UNIQUE INDEX widgets_order ON widgets (dashboard_id, sort_key);
CREATE UNIQUE INDEX widgets_name ON widgets (dashboard_id, name);
CREATE INDEX project_tabs_dashboard ON project_tabs (dashboard_id);
CREATE INDEX submissions_form ON submissions (project_id, form, received_at);
CREATE INDEX submissions_unlogged ON submissions (received_at) WHERE unlogged_event IS NOT NULL;
CREATE INDEX submissions_archived ON submissions (archived_at) WHERE archived_at IS NOT NULL;
CREATE INDEX submissions_pending ON submissions (received_at)
    WHERE pending_event IS NOT NULL AND spam_at IS NULL AND spam_check IS NOT 'pending';
CREATE INDEX idx_submissions_spam ON submissions (project_id, form, spam_at) WHERE spam_at IS NOT NULL;
CREATE INDEX idx_submissions_spam_pending ON submissions (received_at) WHERE spam_check = 'pending';
CREATE INDEX idx_widget_shares_widget ON widget_shares (widget_id);
CREATE INDEX idx_widget_shares_archive ON widget_shares (archive_at) WHERE archive_at IS NOT NULL;
CREATE INDEX notifications_active ON notifications (archived_at, id);
CREATE INDEX notifications_pending ON notifications (delivery, id) WHERE delivery = 'pending';
CREATE UNIQUE INDEX alerts_live_name ON alerts (project_id, name) WHERE archived_at IS NULL;
CREATE INDEX alert_evaluations_alert ON alert_evaluations (alert_id, id);
CREATE INDEX alert_evaluations_at ON alert_evaluations (at);

-- A new dashboard is a group of one.
CREATE TRIGGER dashboards_own_group AFTER INSERT ON dashboards
WHEN NEW.group_id = 0
BEGIN
  UPDATE dashboards SET group_id = NEW.id WHERE id = NEW.id;
END;

-- A group's title goes with its last dashboard.
CREATE TRIGGER dashboard_groups_gone_delete AFTER DELETE ON dashboards
BEGIN
  DELETE FROM dashboard_groups WHERE group_id = OLD.group_id
    AND NOT EXISTS (SELECT 1 FROM dashboards WHERE group_id = OLD.group_id);
END;

CREATE TRIGGER dashboard_groups_gone_update AFTER UPDATE OF group_id ON dashboards
WHEN NEW.group_id <> OLD.group_id
BEGIN
  DELETE FROM dashboard_groups WHERE group_id = OLD.group_id
    AND NOT EXISTS (SELECT 1 FROM dashboards WHERE group_id = OLD.group_id);
END;

-- A user dashboard taken out of the sidebar is archived, not orphaned.
CREATE TRIGGER dashboards_user_orphaned AFTER UPDATE OF sidebar ON dashboards
WHEN NEW.owner = 'user' AND NEW.sidebar = 0 AND NEW.archived_at IS NULL
BEGIN
  UPDATE dashboards SET archived_at = strftime('%Y-%m-%dT%H:%M:%SZ','now'), sidebar = 1,
      updated_at = strftime('%Y-%m-%dT%H:%M:%SZ','now')
    WHERE id = NEW.id;
END;

CREATE TRIGGER dashboards_user_orphaned_insert AFTER INSERT ON dashboards
WHEN NEW.owner = 'user' AND NEW.sidebar = 0 AND NEW.archived_at IS NULL
BEGIN
  UPDATE dashboards SET archived_at = strftime('%Y-%m-%dT%H:%M:%SZ','now'), sidebar = 1,
      updated_at = strftime('%Y-%m-%dT%H:%M:%SZ','now')
    WHERE id = NEW.id;
END;

-- Every project gets the built-in project tabs, and a new built-in tab
-- reaches every project, last.
CREATE TRIGGER project_tabs_new_project AFTER INSERT ON projects
BEGIN
  INSERT INTO project_tabs (project_id, dashboard_id, sort_key)
    SELECT NEW.id, d.id, d.sort_key FROM dashboards d
    WHERE d.project_tab = 1 AND d.archived_at IS NULL;
END;

CREATE TRIGGER project_tabs_new_builtin AFTER INSERT ON dashboards
WHEN NEW.owner = 'system' AND NEW.project_tab = 1
BEGIN
  INSERT INTO project_tabs (project_id, dashboard_id, sort_key)
    SELECT p.id, NEW.id,
           COALESCE((SELECT MAX(pt.sort_key) FROM project_tabs pt WHERE pt.project_id = p.id) || 'V', 'a0')
      FROM projects p;
END;

INSERT INTO meta (key, value) VALUES ('config_version', '1');
-- Ids below 1000 are the system dashboards': the ones agents make start at
-- 1001. Projects are AUTOINCREMENT so a deleted project's id never returns.
INSERT INTO sqlite_sequence (name, seq) VALUES ('projects', 0), ('dashboards', 1000);
-- The versions before 54, so a v0.29 binary reads this database as its own.
WITH RECURSIVE v(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM v WHERE n < 53)
INSERT INTO schema_migrations (version) SELECT n FROM v;
