package sync

const schemaVersion = 3

const schema = `
-- Schema version tracking
CREATE TABLE IF NOT EXISTS schema_version (
    version INTEGER PRIMARY KEY
);

-- Sync metadata (singleton row)
CREATE TABLE IF NOT EXISTS sync_state (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    history_id TEXT NOT NULL,
    server_index INTEGER NOT NULL DEFAULT 0,
    last_sync_at INTEGER
);

-- Core entities
CREATE TABLE IF NOT EXISTS areas (
    uuid TEXT PRIMARY KEY,
    title TEXT NOT NULL DEFAULT '',
    "index" INTEGER DEFAULT 0,
    deleted INTEGER DEFAULT 0
);

CREATE TABLE IF NOT EXISTS tags (
    uuid TEXT PRIMARY KEY,
    title TEXT NOT NULL DEFAULT '',
    shortcut TEXT DEFAULT '',
    parent_uuid TEXT,
    "index" INTEGER DEFAULT 0,
    deleted INTEGER DEFAULT 0
);

CREATE TABLE IF NOT EXISTS tasks (
    uuid TEXT PRIMARY KEY,
    type INTEGER NOT NULL DEFAULT 0,
    title TEXT NOT NULL DEFAULT '',
    note TEXT DEFAULT '',
    status INTEGER NOT NULL DEFAULT 0,
    schedule INTEGER NOT NULL DEFAULT 0,
    scheduled_date INTEGER,
    deadline_date INTEGER,
    completion_date INTEGER,
    creation_date INTEGER,
    modification_date INTEGER,
    "index" INTEGER DEFAULT 0,
    today_index INTEGER DEFAULT 0,
    in_trash INTEGER DEFAULT 0,
    area_uuid TEXT,
    project_uuid TEXT,
    heading_uuid TEXT,
    alarm_time_offset INTEGER,
    recurrence_rule TEXT,
    deleted INTEGER DEFAULT 0
);

CREATE TABLE IF NOT EXISTS checklist_items (
    uuid TEXT PRIMARY KEY,
    task_uuid TEXT,
    title TEXT NOT NULL DEFAULT '',
    status INTEGER NOT NULL DEFAULT 0,
    "index" INTEGER DEFAULT 0,
    creation_date INTEGER,
    completion_date INTEGER,
    deleted INTEGER DEFAULT 0
);

-- Junction tables
CREATE TABLE IF NOT EXISTS task_tags (
    task_uuid TEXT NOT NULL,
    tag_uuid TEXT NOT NULL,
    PRIMARY KEY (task_uuid, tag_uuid)
);

CREATE TABLE IF NOT EXISTS area_tags (
    area_uuid TEXT NOT NULL,
    tag_uuid TEXT NOT NULL,
    PRIMARY KEY (area_uuid, tag_uuid)
);

-- Old change log rows retain their original keys during projection upgrades.
CREATE TABLE IF NOT EXISTS legacy_ids (old_id TEXT PRIMARY KEY, current_id TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_legacy_current ON legacy_ids(current_id);

-- Change log
CREATE TABLE IF NOT EXISTS change_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    server_index INTEGER NOT NULL,
    synced_at INTEGER NOT NULL,
    change_type TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    entity_uuid TEXT NOT NULL,
    payload TEXT
);

CREATE INDEX IF NOT EXISTS idx_change_log_synced_at ON change_log(synced_at);
CREATE INDEX IF NOT EXISTS idx_change_log_entity ON change_log(entity_type, entity_uuid);
CREATE INDEX IF NOT EXISTS idx_change_log_server_index ON change_log(server_index);

-- Task query indexes
CREATE INDEX IF NOT EXISTS idx_tasks_type ON tasks(type);
CREATE INDEX IF NOT EXISTS idx_tasks_schedule ON tasks(schedule);
CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);
CREATE INDEX IF NOT EXISTS idx_tasks_scheduled_date ON tasks(scheduled_date);
CREATE INDEX IF NOT EXISTS idx_tasks_in_trash ON tasks(in_trash);
CREATE INDEX IF NOT EXISTS idx_tasks_deleted ON tasks(deleted);
CREATE INDEX IF NOT EXISTS idx_tasks_area_uuid ON tasks(area_uuid);
CREATE INDEX IF NOT EXISTS idx_tasks_project_uuid ON tasks(project_uuid);

-- Checklist item index
CREATE INDEX IF NOT EXISTS idx_checklist_items_task_uuid ON checklist_items(task_uuid);
`

// Existing v2 projections ignored parts of the history. Leave both the old
// projection and its log intact until a complete replay can commit.
const migration3 = `
ALTER TABLE tasks ADD COLUMN start_bucket INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN today_reference_date INTEGER;
ALTER TABLE sync_state ADD COLUMN group_today_by_parent INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sync_state ADD COLUMN needs_replay INTEGER NOT NULL DEFAULT 0;
UPDATE sync_state SET needs_replay = 1 WHERE server_index > 0;
`

func (s *Syncer) migrate() error {
	tx, err := s.rawDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The base schema also contains every index added in v2.
	if _, err = tx.Exec(schema); err != nil {
		return err
	}
	var version int
	if err = tx.QueryRow("SELECT COALESCE(MAX(version),0) FROM schema_version").Scan(&version); err != nil {
		return err
	}
	if version < schemaVersion {
		if _, err = tx.Exec(migration3); err != nil {
			return err
		}
		if version == 0 {
			_, err = tx.Exec("INSERT INTO schema_version VALUES (?)", schemaVersion)
		} else {
			_, err = tx.Exec("UPDATE schema_version SET version=?", schemaVersion)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
