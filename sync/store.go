package sync

import (
	"database/sql"
	"time"

	things "github.com/pdurlej/things-cloud-sdk"
)

func unix(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.Unix()
}

func asTime(n *int64) *time.Time {
	if n == nil {
		return nil
	}
	d := time.Unix(*n, 0).UTC()
	return &d
}

func firstID(ids []string) any {
	if len(ids) == 0 || ids[0] == "" {
		return nil
	}
	return ids[0]
}

func ids(id sql.NullString) []string {
	if id.String == "" {
		return nil
	}
	return []string{id.String}
}

// getTask also retrieves soft-deleted objects for change history.
func (s *Syncer) getTask(uuid string) (*things.Task, error) {
	row := s.db.QueryRow(`
  SELECT uuid, type, title, note, status, schedule, scheduled_date, deadline_date,
   completion_date, creation_date, modification_date, "index", today_index, in_trash,
   area_uuid, project_uuid, heading_uuid, alarm_time_offset, start_bucket, today_reference_date
  FROM tasks WHERE uuid = ?
 `, uuid)
	var t things.Task
	var scheduled, deadline, completed, created, modified, reference *int64
	var area, project, heading sql.NullString
	err := row.Scan(&t.UUID, &t.Type, &t.Title, &t.Note, &t.Status, &t.Schedule,
		&scheduled, &deadline, &completed, &created, &modified, &t.Index, &t.TodayIndex,
		&t.InTrash, &area, &project, &heading, &t.AlarmTimeOffset, &t.StartBucket, &reference)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if created != nil {
		t.CreationDate = time.Unix(*created, 0).UTC()
	}
	t.ScheduledDate, t.DeadlineDate = asTime(scheduled), asTime(deadline)
	t.CompletionDate, t.ModificationDate = asTime(completed), asTime(modified)
	t.TodayIndexReferenceDate = asTime(reference)
	t.AreaIDs, t.ParentTaskIDs, t.ActionGroupIDs = ids(area), ids(project), ids(heading)

	// Load tags from junction table
	rows, err := s.db.Query(`SELECT tag_uuid FROM task_tags WHERE task_uuid = ?`, uuid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var tagUUID string
		if err := rows.Scan(&tagUUID); err != nil {
			return nil, err
		}
		t.TagIDs = append(t.TagIDs, tagUUID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &t, nil
}

// saveTask inserts or updates a task in the database.
func (s *Syncer) saveTask(t *things.Task) error {
	_, err := s.db.Exec(`
  INSERT OR REPLACE INTO tasks (
   uuid, type, title, note, status, schedule, scheduled_date, deadline_date, completion_date,
   creation_date, modification_date, "index", today_index, in_trash, area_uuid, project_uuid,
   heading_uuid, alarm_time_offset, start_bucket, today_reference_date
  ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
 `, t.UUID, t.Type, t.Title, t.Note, t.Status, t.Schedule, unix(t.ScheduledDate), unix(t.DeadlineDate),
		unix(t.CompletionDate), unix(&t.CreationDate), unix(t.ModificationDate), t.Index, t.TodayIndex,
		t.InTrash, firstID(t.AreaIDs), firstID(t.ParentTaskIDs), firstID(t.ActionGroupIDs), t.AlarmTimeOffset,
		t.StartBucket, unix(t.TodayIndexReferenceDate))
	if err != nil {
		return err
	}

	// Delete and re-insert task_tags entries
	_, err = s.db.Exec(`DELETE FROM task_tags WHERE task_uuid = ?`, t.UUID)
	if err != nil {
		return err
	}

	for _, tagID := range t.TagIDs {
		_, err = s.db.Exec(`INSERT INTO task_tags (task_uuid, tag_uuid) VALUES (?, ?)`, t.UUID, tagID)
		if err != nil {
			return err
		}
	}

	return nil
}

// markTaskDeleted soft-deletes a task by setting its deleted flag to 1.
func (s *Syncer) markTaskDeleted(uuid string) error {
	_, err := s.db.Exec(`UPDATE tasks SET deleted = 1 WHERE uuid = ?`, uuid)
	return err
}

// getArea retrieves an area by UUID from the database.
// Returns nil, nil if the area is not found or is deleted.
func (s *Syncer) getArea(uuid string) (*things.Area, error) {
	row := s.db.QueryRow(`
		SELECT uuid, title, "index"
		FROM areas
		WHERE uuid = ? AND deleted = 0
	`, uuid)

	var a things.Area
	err := row.Scan(&a.UUID, &a.Title, &a.Index)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return &a, nil
}

// saveArea inserts or updates an area in the database.
func (s *Syncer) saveArea(a *things.Area) error {
	_, err := s.db.Exec(`
		INSERT OR REPLACE INTO areas (uuid, title, "index", deleted)
		VALUES (?, ?, ?, 0)
	`, a.UUID, a.Title, a.Index)
	return err
}

// markAreaDeleted soft-deletes an area by setting its deleted flag to 1.
func (s *Syncer) markAreaDeleted(uuid string) error {
	_, err := s.db.Exec(`UPDATE areas SET deleted = 1 WHERE uuid = ?`, uuid)
	return err
}

// getTag retrieves a tag by UUID from the database.
// Returns nil, nil if the tag is not found or is deleted.
func (s *Syncer) getTag(uuid string) (*things.Tag, error) {
	row := s.db.QueryRow(`
		SELECT uuid, title, shortcut, parent_uuid
		FROM tags
		WHERE uuid = ? AND deleted = 0
	`, uuid)

	var (
		t          things.Tag
		shortcut   sql.NullString
		parentUUID sql.NullString
	)

	err := row.Scan(&t.UUID, &t.Title, &shortcut, &parentUUID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	if shortcut.Valid {
		t.ShortHand = shortcut.String
	}
	if parentUUID.Valid && parentUUID.String != "" {
		t.ParentTagIDs = []string{parentUUID.String}
	}

	return &t, nil
}

// saveTag inserts or updates a tag in the database.
func (s *Syncer) saveTag(t *things.Tag) error {
	var parentUUID sql.NullString
	if len(t.ParentTagIDs) > 0 && t.ParentTagIDs[0] != "" {
		parentUUID = sql.NullString{String: t.ParentTagIDs[0], Valid: true}
	}

	_, err := s.db.Exec(`
		INSERT OR REPLACE INTO tags (uuid, title, shortcut, parent_uuid, deleted)
		VALUES (?, ?, ?, ?, 0)
	`, t.UUID, t.Title, t.ShortHand, parentUUID)
	return err
}

// markTagDeleted soft-deletes a tag by setting its deleted flag to 1.
func (s *Syncer) markTagDeleted(uuid string) error {
	_, err := s.db.Exec(`UPDATE tags SET deleted = 1 WHERE uuid = ?`, uuid)
	return err
}

// getChecklistItem retrieves a checklist item by UUID from the database.
// Returns nil, nil if the checklist item is not found or is deleted.
func (s *Syncer) getChecklistItem(uuid string) (*things.CheckListItem, error) {
	row := s.db.QueryRow(`
		SELECT uuid, task_uuid, title, status, "index", creation_date, completion_date
		FROM checklist_items
		WHERE uuid = ? AND deleted = 0
	`, uuid)

	var (
		c              things.CheckListItem
		taskUUID       sql.NullString
		status         int
		creationDate   sql.NullInt64
		completionDate sql.NullInt64
	)

	err := row.Scan(&c.UUID, &taskUUID, &c.Title, &status, &c.Index, &creationDate, &completionDate)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	c.Status = things.TaskStatus(status)

	if taskUUID.Valid && taskUUID.String != "" {
		c.TaskIDs = []string{taskUUID.String}
	}
	if creationDate.Valid {
		c.CreationDate = time.Unix(creationDate.Int64, 0).UTC()
	}
	if completionDate.Valid {
		ts := time.Unix(completionDate.Int64, 0).UTC()
		c.CompletionDate = &ts
	}

	return &c, nil
}

// saveChecklistItem inserts or updates a checklist item in the database.
func (s *Syncer) saveChecklistItem(c *things.CheckListItem) error {
	var taskUUID sql.NullString
	if len(c.TaskIDs) > 0 && c.TaskIDs[0] != "" {
		taskUUID = sql.NullString{String: c.TaskIDs[0], Valid: true}
	}

	var creationDate, completionDate sql.NullInt64
	if !c.CreationDate.IsZero() {
		creationDate = sql.NullInt64{Int64: c.CreationDate.Unix(), Valid: true}
	}
	if c.CompletionDate != nil {
		completionDate = sql.NullInt64{Int64: c.CompletionDate.Unix(), Valid: true}
	}

	_, err := s.db.Exec(`
		INSERT OR REPLACE INTO checklist_items (uuid, task_uuid, title, status, "index", creation_date, completion_date, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0)
	`, c.UUID, taskUUID, c.Title, int(c.Status), c.Index, creationDate, completionDate)
	return err
}

// markChecklistItemDeleted soft-deletes a checklist item by setting its deleted flag to 1.
func (s *Syncer) markChecklistItemDeleted(uuid string) error {
	_, err := s.db.Exec(`UPDATE checklist_items SET deleted = 1 WHERE uuid = ?`, uuid)
	return err
}

// getSyncState retrieves the current sync state from the database.
// Returns "", 0, nil if no sync state exists.
func (s *Syncer) getSyncState() (historyID string, serverIndex int, err error) {
	row := s.db.QueryRow(`
		SELECT history_id, server_index
		FROM sync_state
		WHERE id = 1
	`)

	err = row.Scan(&historyID, &serverIndex)
	if err == sql.ErrNoRows {
		return "", 0, nil
	}
	if err != nil {
		return "", 0, err
	}

	return historyID, serverIndex, nil
}

// saveSyncState saves the current sync state to the database.
func (s *Syncer) saveSyncState(historyID string, serverIndex int) error {
	_, err := s.db.Exec(`
		INSERT INTO sync_state (id, history_id, server_index, last_sync_at)
  VALUES (1, ?, ?, ?)
  ON CONFLICT(id) DO UPDATE SET history_id=excluded.history_id, server_index=excluded.server_index,
   last_sync_at=excluded.last_sync_at, needs_replay=0
	`, historyID, serverIndex, time.Now().Unix())
	return err
}

// logChange records a change in the change log.
func (s *Syncer) logChange(serverIndex int, change Change, payload string) error {
	_, err := s.db.Exec(`
		INSERT INTO change_log (server_index, synced_at, change_type, entity_type, entity_uuid, payload)
		VALUES (?, ?, ?, ?, ?, ?)
	`, serverIndex, time.Now().Unix(), change.ChangeType(), change.EntityType(), change.EntityUUID(), payload)
	return err
}
