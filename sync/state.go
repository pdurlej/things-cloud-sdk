package sync

import (
	"database/sql"
	"strings"
	"time"

	things "github.com/pdurlej/things-cloud-sdk"
	"github.com/pdurlej/things-cloud-sdk/internal/cloudid"
	"github.com/pdurlej/things-cloud-sdk/internal/tasks"
)

// State provides read-only access to the synced Things state
type State struct {
	db dbExecutor
}

// State returns a read-only view of the current aggregated state
func (s *Syncer) State() *State {
	return &State{db: s.rawDB}
}

// QueryOpts controls filtering for state queries
type QueryOpts struct {
	IncludeCompleted bool
	IncludeTrashed   bool
}

// Keep legacy identifiers usable while a v2 database awaits its first sync.
func (st *State) resolveID(id string) string {
	canonical := cloudid.Canonical(id)
	if canonical != id {
		var pending bool
		if st.db.QueryRow("SELECT needs_replay FROM sync_state WHERE id=1").Scan(&pending) == nil && pending {
			return id
		}
	}
	return canonical
}

// Task retrieves a task by UUID
func (st *State) Task(uuid string) (*things.Task, error) {
	return (&Syncer{db: st.db}).getTask(st.resolveID(uuid))
}

// Area retrieves an area by UUID
func (st *State) Area(uuid string) (*things.Area, error) {
	return (&Syncer{db: st.db}).getArea(st.resolveID(uuid))
}

// Tag retrieves a tag by UUID
func (st *State) Tag(uuid string) (*things.Tag, error) {
	return (&Syncer{db: st.db}).getTag(st.resolveID(uuid))
}

// AllTasks returns all tasks matching the query options
func (st *State) AllTasks(opts QueryOpts) ([]*things.Task, error) {
	query := `SELECT uuid FROM tasks WHERE type = 0 AND deleted = 0`
	query = applyTaskQueryOpts(query, opts)
	query += ` ORDER BY "index"`
	return st.queryTasks(query)
}

// AllProjects returns all projects
func (st *State) AllProjects(opts QueryOpts) ([]*things.Task, error) {
	query := `SELECT uuid FROM tasks WHERE type = 1 AND deleted = 0`
	query = applyTaskQueryOpts(query, opts)
	query += ` ORDER BY "index"`
	return st.queryTasks(query)
}

// AllAreas returns all areas
func (st *State) AllAreas() ([]*things.Area, error) {
	rows, err := st.db.Query(`SELECT uuid, title, "index" FROM areas WHERE deleted = 0 ORDER BY "index"`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var areas []*things.Area
	for rows.Next() {
		var a things.Area
		if err := rows.Scan(&a.UUID, &a.Title, &a.Index); err != nil {
			return nil, err
		}
		areas = append(areas, &a)
	}
	return areas, nil
}

// AllTags returns all tags
func (st *State) AllTags() ([]*things.Tag, error) {
	rows, err := st.db.Query(`SELECT uuid, title, shortcut FROM tags WHERE deleted = 0 ORDER BY "index"`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tags []*things.Tag
	for rows.Next() {
		var t things.Tag
		if err := rows.Scan(&t.UUID, &t.Title, &t.ShortHand); err != nil {
			return nil, err
		}
		tags = append(tags, &t)
	}
	return tags, nil
}

// TasksInInbox returns tasks in the Inbox
func (st *State) TasksInInbox(opts QueryOpts) ([]*things.Task, error) {
	query := `SELECT uuid FROM tasks WHERE type = 0 AND schedule = 0 AND deleted = 0`
	query = applyTaskQueryOpts(query, opts)
	query += ` ORDER BY "index"`
	return st.queryTasks(query)
}

// TasksInToday includes unfinished work carried over from previous days.
func (st *State) TasksInToday(opts QueryOpts) ([]*things.Task, error) {
	tomorrow := tasks.Tomorrow(time.Now()).Unix()
	query := `SELECT t.uuid FROM tasks t
  LEFT JOIN tasks h ON h.uuid = t.heading_uuid AND h.deleted = 0
  LEFT JOIN tasks p ON p.uuid = COALESCE(h.project_uuid, t.project_uuid) AND p.deleted = 0
  LEFT JOIN areas a ON a.uuid = CASE WHEN p.uuid IS NULL THEN t.area_uuid ELSE p.area_uuid END AND a.deleted = 0
  LEFT JOIN sync_state prefs ON prefs.id = 1
  WHERE t.type = 0 AND t.schedule = 1 AND t.deleted = 0
   AND (t.scheduled_date < ? OR t.deadline_date < ?)`
	if !opts.IncludeCompleted {
		query += " AND t.status = 0 AND COALESCE(p.status, 0) = 0"
	}
	if !opts.IncludeTrashed {
		query += " AND t.in_trash = 0 AND COALESCE(p.in_trash, 0) = 0"
	}
	query += ` ORDER BY t.start_bucket,
  CASE WHEN prefs.group_today_by_parent THEN (p.uuid IS NOT NULL OR t.area_uuid IS NOT NULL) END,
  CASE WHEN prefs.group_today_by_parent THEN COALESCE(a."index", 0) END,
  CASE WHEN prefs.group_today_by_parent THEN CASE WHEN p.uuid IS NULL THEN t.area_uuid ELSE p.area_uuid END END,
  CASE WHEN prefs.group_today_by_parent THEN COALESCE(p."index", 0) END,
  CASE WHEN prefs.group_today_by_parent THEN p.uuid END,
  COALESCE(t.today_reference_date, t.scheduled_date, t.deadline_date) DESC, t.today_index, t."index", t.uuid`
	return st.queryTasks(query, tomorrow, tomorrow)
}

// TasksInAnytime returns tasks in Anytime.
func (st *State) TasksInAnytime(opts QueryOpts) ([]*things.Task, error) {
	query := `SELECT uuid FROM tasks WHERE type = 0 AND schedule = 1 AND scheduled_date IS NULL AND deleted = 0`
	query = applyTaskQueryOpts(query, opts)
	query += ` ORDER BY "index"`
	return st.queryTasks(query)
}

// TasksInSomeday returns tasks in Someday.
func (st *State) TasksInSomeday(opts QueryOpts) ([]*things.Task, error) {
	query := `SELECT uuid FROM tasks WHERE type = 0 AND schedule = 2 AND scheduled_date IS NULL AND deleted = 0`
	query = applyTaskQueryOpts(query, opts)
	query += ` ORDER BY "index"`
	return st.queryTasks(query)
}

// TasksInUpcoming returns tasks scheduled for future dates.
func (st *State) TasksInUpcoming(opts QueryOpts) ([]*things.Task, error) {
	tomorrow := tasks.Tomorrow(time.Now())

	query := `SELECT uuid FROM tasks WHERE type = 0 AND schedule = 2
		AND scheduled_date >= ? AND deleted = 0`
	query = applyTaskQueryOpts(query, opts)
	query += ` ORDER BY scheduled_date, "index"`

	return st.queryTasks(query, tomorrow.Unix())
}

// TasksInProject returns tasks belonging to a project
func (st *State) TasksInProject(projectUUID string, opts QueryOpts) ([]*things.Task, error) {
	query := `SELECT uuid FROM tasks WHERE type = 0 AND project_uuid = ? AND deleted = 0`
	query = applyTaskQueryOpts(query, opts)
	query += ` ORDER BY "index"`
	return st.queryTasks(query, st.resolveID(projectUUID))
}

// TasksInArea returns tasks belonging to an area
func (st *State) TasksInArea(areaUUID string, opts QueryOpts) ([]*things.Task, error) {
	query := `SELECT uuid FROM tasks WHERE type = 0 AND area_uuid = ? AND deleted = 0`
	query = applyTaskQueryOpts(query, opts)
	query += ` ORDER BY "index"`
	return st.queryTasks(query, st.resolveID(areaUUID))
}

// AllHeadings returns all headings.
func (st *State) AllHeadings(opts QueryOpts) ([]*things.Task, error) {
	query := `SELECT uuid FROM tasks WHERE type = 2 AND deleted = 0`
	query = applyTaskQueryOpts(query, opts)
	query += ` ORDER BY "index"`
	return st.queryTasks(query)
}

// HeadingsInProject returns headings belonging to a project.
func (st *State) HeadingsInProject(projectUUID string, opts QueryOpts) ([]*things.Task, error) {
	query := `SELECT uuid FROM tasks WHERE type = 2 AND project_uuid = ? AND deleted = 0`
	query = applyTaskQueryOpts(query, opts)
	query += ` ORDER BY "index"`
	return st.queryTasks(query, st.resolveID(projectUUID))
}

// TasksUnderHeading returns tasks belonging to a heading.
func (st *State) TasksUnderHeading(headingUUID string, opts QueryOpts) ([]*things.Task, error) {
	query := `SELECT uuid FROM tasks WHERE type = 0 AND heading_uuid = ? AND deleted = 0`
	query = applyTaskQueryOpts(query, opts)
	query += ` ORDER BY "index"`
	return st.queryTasks(query, st.resolveID(headingUUID))
}

// TasksWithTag returns tasks tagged with the given tag UUID.
func (st *State) TasksWithTag(tagUUID string, opts QueryOpts) ([]*things.Task, error) {
	query := `
		SELECT t.uuid
		FROM tasks t
		INNER JOIN task_tags tt ON tt.task_uuid = t.uuid
		WHERE t.type = 0 AND tt.tag_uuid = ? AND t.deleted = 0`
	query = applyTaskQueryOpts(query, opts)
	query += ` ORDER BY t."index"`
	return st.queryTasks(query, st.resolveID(tagUUID))
}

// SearchTasks returns tasks whose title or note contains query.
func (st *State) SearchTasks(query string, opts QueryOpts) ([]*things.Task, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []*things.Task{}, nil
	}

	sqlQuery := `
		SELECT uuid
		FROM tasks
		WHERE type = 0 AND deleted = 0
			AND (title LIKE ? ESCAPE '\' OR note LIKE ? ESCAPE '\')`
	sqlQuery = applyTaskQueryOpts(sqlQuery, opts)
	sqlQuery += ` ORDER BY "index"`

	pattern := likePattern(query)
	return st.queryTasks(sqlQuery, pattern, pattern)
}

// ChecklistItems returns checklist items for a task
func (st *State) ChecklistItems(taskUUID string) ([]*things.CheckListItem, error) {
	rows, err := st.db.Query(`
		SELECT uuid, title, status, "index"
		FROM checklist_items
		WHERE task_uuid = ? AND deleted = 0
		ORDER BY "index"
	`, st.resolveID(taskUUID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []*things.CheckListItem
	for rows.Next() {
		var c things.CheckListItem
		var status int
		if err := rows.Scan(&c.UUID, &c.Title, &status, &c.Index); err != nil {
			return nil, err
		}
		c.Status = things.TaskStatus(status)
		c.TaskIDs = []string{taskUUID}
		items = append(items, &c)
	}
	return items, nil
}

// Helper methods

func (st *State) queryTasks(query string, args ...any) ([]*things.Task, error) {
	rows, err := st.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return st.scanTaskUUIDs(rows)
}

func (st *State) scanTaskUUIDs(rows *sql.Rows) ([]*things.Task, error) {
	var tasks []*things.Task
	syncer := &Syncer{db: st.db}

	for rows.Next() {
		var uuid string
		if err := rows.Scan(&uuid); err != nil {
			return nil, err
		}
		task, err := syncer.getTask(st.resolveID(uuid))
		if err != nil {
			return nil, err
		}
		if task != nil {
			tasks = append(tasks, task)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return tasks, nil
}

func applyTaskQueryOpts(query string, opts QueryOpts) string {
	if !opts.IncludeCompleted {
		query += " AND status != 3"
	}
	if !opts.IncludeTrashed {
		query += " AND in_trash = 0"
	}
	return query
}

func likePattern(query string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + replacer.Replace(query) + "%"
}
