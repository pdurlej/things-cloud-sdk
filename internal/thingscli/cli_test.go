package thingscli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	thingscloud "github.com/pdurlej/things-cloud-sdk"
	memory "github.com/pdurlej/things-cloud-sdk/state/memory"
)

func requirePayloadMap(t *testing.T, env any) map[string]any {
	t.Helper()
	envelope, ok := env.(writeEnvelope)
	if !ok {
		t.Fatalf("expected writeEnvelope, got %T", env)
	}
	payload, ok := envelope.payload.(map[string]any)
	if !ok {
		t.Fatalf("expected map payload, got %T", envelope.payload)
	}
	return payload
}

func assertAnytimeSchedule(t *testing.T, payload map[string]any) {
	t.Helper()
	if payload["st"] != 1 {
		t.Fatalf("st = %v, want 1", payload["st"])
	}
	if payload["sr"] != nil {
		t.Fatalf("sr = %v, want nil", payload["sr"])
	}
	if payload["tir"] != nil {
		t.Fatalf("tir = %v, want nil", payload["tir"])
	}
}

func TestTaskUpdateAnytimeClearsScheduleDates(t *testing.T) {
	payload := newTaskUpdate().Project("project-1").Anytime().build()

	assertAnytimeSchedule(t, payload)
	if got := payload["pr"]; got == nil {
		t.Fatal("project field was not set")
	}
}

func TestHasExplicitSchedule(t *testing.T) {
	tests := []struct {
		name string
		opts map[string]string
		want bool
	}{
		{
			name: "none",
			opts: map[string]string{},
			want: false,
		},
		{
			name: "when",
			opts: map[string]string{"when": "today"},
			want: true,
		},
		{
			name: "scheduled",
			opts: map[string]string{"scheduled": "2026-05-20"},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasExplicitSchedule(tt.opts); got != tt.want {
				t.Fatalf("hasExplicitSchedule() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStripBoolFlag(t *testing.T) {
	args, found := stripBoolFlag([]string{"--dry-run", "Task", "--when", "today", "--dry-run"}, "dry-run")
	if !found {
		t.Fatal("dry-run flag was not detected")
	}
	want := []string{"Task", "--when", "today"}
	if len(args) != len(want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("args = %v, want %v", args, want)
		}
	}
}

func TestIsHelpInvocation(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "top-level long flag", args: []string{"--help"}, want: true},
		{name: "top-level short flag", args: []string{"-h"}, want: true},
		{name: "help command", args: []string{"help"}, want: true},
		{name: "subcommand long flag", args: []string{"list", "--help"}, want: true},
		{name: "subcommand short flag", args: []string{"create", "-h"}, want: true},
		{name: "task title help", args: []string{"create", "help"}, want: false},
		{name: "normal command", args: []string{"today"}, want: false},
		{name: "empty", args: nil, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isHelpInvocation(tt.args); got != tt.want {
				t.Fatalf("isHelpInvocation(%v) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

func TestBuildChecklistItemEnvelopes(t *testing.T) {
	envelopes := buildChecklistItemEnvelopes("task-1", []string{"First", "Second"})
	if len(envelopes) != 2 {
		t.Fatalf("len(envelopes) = %d, want 2", len(envelopes))
	}

	bs, err := json.Marshal(envelopes[0])
	if err != nil {
		t.Fatalf("marshal envelope failed: %v", err)
	}
	var wire struct {
		E string `json:"e"`
		P struct {
			Tt string   `json:"tt"`
			Ts []string `json:"ts"`
		} `json:"p"`
	}
	if err := json.Unmarshal(bs, &wire); err != nil {
		t.Fatalf("unmarshal wire failed: %v", err)
	}
	if wire.E != "ChecklistItem3" {
		t.Fatalf("kind = %q, want ChecklistItem3", wire.E)
	}
	if wire.P.Tt != "First" {
		t.Fatalf("title = %q, want First", wire.P.Tt)
	}
	if len(wire.P.Ts) != 1 || wire.P.Ts[0] != "task-1" {
		t.Fatalf("task refs = %v, want [task-1]", wire.P.Ts)
	}
}

func TestParseOutputArgs(t *testing.T) {
	args, format := parseOutputArgs([]string{"--today", "--format", "simple", "--area", "Work"})
	if format != "simple" {
		t.Fatalf("format = %q, want simple", format)
	}
	want := []string{"--today", "--area", "Work"}
	if len(args) != len(want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("args = %v, want %v", args, want)
		}
	}

	args, format = parseOutputArgs([]string{"--simple", "--inbox"})
	if format != "simple" {
		t.Fatalf("format = %q, want simple", format)
	}
	want = []string{"--inbox"}
	if len(args) != len(want) || args[0] != want[0] {
		t.Fatalf("args = %v, want %v", args, want)
	}
}

func TestTasksToSimpleOutput(t *testing.T) {
	tasks := []TaskOutput{
		{UUID: "open-1", Title: "Open Task"},
		{UUID: "done-1", Title: "Done Task", Status: int(thingscloud.TaskStatusCompleted)},
		{UUID: "trash-1", Title: "Trash Task", InTrash: true},
	}

	got := tasksToSimpleOutput(tasks)
	wantStatus := []string{"open", "completed", "trashed"}
	for i := range wantStatus {
		if got[i].Status != wantStatus[i] {
			t.Fatalf("status[%d] = %q, want %q", i, got[i].Status, wantStatus[i])
		}
	}
	if got[0].UUID != "open-1" || got[0].Title != "Open Task" {
		t.Fatalf("simple task = %#v, want uuid/title from full output", got[0])
	}
}

func TestBatchMoveToProjectUsesNullScheduleDates(t *testing.T) {
	env, _, err := buildBatchMoveToProject(BatchOp{
		UUID:    "task-1",
		Project: "project-1",
	})
	if err != nil {
		t.Fatalf("buildBatchMoveToProject failed: %v", err)
	}

	payload := requirePayloadMap(t, env)
	assertAnytimeSchedule(t, payload)

	bs, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("MarshalJSON failed: %v", err)
	}
	var wire struct {
		P map[string]any `json:"p"`
	}
	if err := json.Unmarshal(bs, &wire); err != nil {
		t.Fatalf("unmarshal wire payload failed: %v", err)
	}
	if wire.P["sr"] != nil {
		t.Fatalf("wire sr = %v, want null", wire.P["sr"])
	}
	if wire.P["tir"] != nil {
		t.Fatalf("wire tir = %v, want null", wire.P["tir"])
	}
}

func TestBatchMoveToAreaUsesNullScheduleDates(t *testing.T) {
	env, _, err := buildBatchMoveToArea(BatchOp{
		UUID: "task-1",
		Area: "area-1",
	})
	if err != nil {
		t.Fatalf("buildBatchMoveToArea failed: %v", err)
	}

	assertAnytimeSchedule(t, requirePayloadMap(t, env))
}

func TestBatchEditAutoAnytimeUsesNullScheduleDates(t *testing.T) {
	tests := []struct {
		name string
		op   BatchOp
	}{
		{
			name: "project",
			op:   BatchOp{UUID: "task-1", Project: "project-1"},
		},
		{
			name: "area",
			op:   BatchOp{UUID: "task-1", Area: "area-1"},
		},
		{
			name: "heading",
			op:   BatchOp{UUID: "task-1", Heading: "heading-1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, _, err := buildBatchEdit(tt.op)
			if err != nil {
				t.Fatalf("buildBatchEdit failed: %v", err)
			}
			assertAnytimeSchedule(t, requirePayloadMap(t, env))
		})
	}
}

func TestBatchEditExplicitWhenWinsOverAutoAnytime(t *testing.T) {
	env, _, err := buildBatchEdit(BatchOp{
		UUID:    "task-1",
		Project: "project-1",
		When:    "someday",
	})
	if err != nil {
		t.Fatalf("buildBatchEdit failed: %v", err)
	}

	payload := requirePayloadMap(t, env)
	if payload["st"] != 2 {
		t.Fatalf("st = %v, want 2", payload["st"])
	}
	if payload["sr"] != nil {
		t.Fatalf("sr = %v, want nil", payload["sr"])
	}
	if payload["tir"] != nil {
		t.Fatalf("tir = %v, want nil", payload["tir"])
	}
}

func TestCreatePayloadWithDailyRepeatDefaultsToScheduledToday(t *testing.T) {
	payload, err := newTaskCreatePayloadWithRepeat("Repeat task", map[string]string{"repeat": "every-day"})
	if err != nil {
		t.Fatalf("newTaskCreatePayloadWithRepeat failed: %v", err)
	}
	if payload.Rr == nil {
		t.Fatal("repeat payload was not set")
	}
	if payload.St != 1 {
		t.Fatalf("St = %d, want 1", payload.St)
	}
	if payload.Sr == nil || payload.Tir == nil {
		t.Fatalf("Sr/Tir = %v/%v, want scheduled first repeat date", payload.Sr, payload.Tir)
	}

	var repeat thingscloud.RepeaterConfiguration
	if err := json.Unmarshal(*payload.Rr, &repeat); err != nil {
		t.Fatalf("unmarshal repeat failed: %v", err)
	}
	if repeat.FrequencyUnit != thingscloud.FrequencyUnitDaily {
		t.Fatalf("FrequencyUnit = %d, want daily", repeat.FrequencyUnit)
	}
	if repeat.Type != int(thingscloud.RepeaterTypeScheduled) {
		t.Fatalf("Type = %d, want scheduled", repeat.Type)
	}
}

func TestCreatePayloadWithWeeklyAfterCompletionRepeat(t *testing.T) {
	payload, err := newTaskCreatePayloadWithRepeat("Repeat task", map[string]string{
		"repeat":       "after-completion:weekly:mon,wed",
		"repeat-start": "2026-05-20",
	})
	if err != nil {
		t.Fatalf("newTaskCreatePayloadWithRepeat failed: %v", err)
	}

	var repeat thingscloud.RepeaterConfiguration
	if err := json.Unmarshal(*payload.Rr, &repeat); err != nil {
		t.Fatalf("unmarshal repeat failed: %v", err)
	}
	if repeat.Type != int(thingscloud.RepeaterTypeAfterCompletion) {
		t.Fatalf("Type = %d, want after-completion", repeat.Type)
	}
	if repeat.FrequencyUnit != thingscloud.FrequencyUnitWeekly {
		t.Fatalf("FrequencyUnit = %d, want weekly", repeat.FrequencyUnit)
	}
	if len(repeat.DetailConfiguration) != 2 {
		t.Fatalf("len(DetailConfiguration) = %d, want 2", len(repeat.DetailConfiguration))
	}
	if repeat.FirstScheduledAt == nil || repeat.FirstScheduledAt.Format("2006-01-02") != "2026-05-20" {
		t.Fatalf("FirstScheduledAt = %v, want 2026-05-20", repeat.FirstScheduledAt)
	}
}

func TestBatchCreateSupportsRepeat(t *testing.T) {
	env, _, err := buildBatchCreate(BatchOp{
		Title:  "Repeat task",
		Repeat: "weekly:mon",
	})
	if err != nil {
		t.Fatalf("buildBatchCreate failed: %v", err)
	}

	var wire struct {
		P struct {
			Rr json.RawMessage `json:"rr"`
		} `json:"p"`
	}
	bs, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	if err := json.Unmarshal(bs, &wire); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if len(wire.P.Rr) == 0 || string(wire.P.Rr) == "null" {
		t.Fatalf("repeat payload = %s, want object", wire.P.Rr)
	}
}

func TestBatchEditCanClearRepeat(t *testing.T) {
	env, _, err := buildBatchEdit(BatchOp{
		UUID:   "task-1",
		Repeat: "none",
	})
	if err != nil {
		t.Fatalf("buildBatchEdit failed: %v", err)
	}
	payload := requirePayloadMap(t, env)
	if _, ok := payload["rr"]; !ok {
		t.Fatal("rr field was not set")
	}
	bs, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var wire struct {
		P map[string]any `json:"p"`
	}
	if err := json.Unmarshal(bs, &wire); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if wire.P["rr"] != nil {
		t.Fatalf("wire rr = %v, want null", wire.P["rr"])
	}
}

func TestCommandNeedsHistoryHead(t *testing.T) {
	tests := []struct {
		cmd  string
		want bool
	}{
		{"list", false},
		{"show", false},
		{"areas", false},
		{"projects", false},
		{"tags", false},
		{"today", false},
		{"inbox", false},
		{"anytime", false},
		{"someday", false},
		{"upcoming", false},
		{"search", false},
		{"completed", false},
		{"logbook", false},
		{"create", true},
		{"edit", true},
		{"complete", true},
		{"trash", true},
		{"batch", true},
	}

	for _, tt := range tests {
		t.Run(tt.cmd, func(t *testing.T) {
			if got := commandNeedsHistoryHead(tt.cmd); got != tt.want {
				t.Fatalf("commandNeedsHistoryHead(%q) = %v, want %v", tt.cmd, got, tt.want)
			}
		})
	}
}

func TestCLIStateCachePathUsesEnvOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	t.Setenv("THINGS_CLI_CACHE", path)

	if got := cliStateCachePath(); got != path {
		t.Fatalf("cliStateCachePath() = %q, want %q", got, path)
	}
}

func TestCLIStateCacheMissingFile(t *testing.T) {
	cache, err := loadCLIStateCache(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatalf("loadCLIStateCache failed: %v", err)
	}
	if cache != nil {
		t.Fatalf("cache = %#v, want nil", cache)
	}
}

func TestCLIStateCacheRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "state.json")
	state := memory.NewState()
	state.Tasks["task-1"] = &thingscloud.Task{
		UUID:  "task-1",
		Title: "Cached Task",
	}
	state.Areas["area-1"] = &thingscloud.Area{
		UUID:  "area-1",
		Title: "Cached Area",
	}

	cache := &cliStateCache{
		HistoryID:   "history-1",
		ServerIndex: 42,
		State:       state,
	}
	if err := saveCLIStateCache(path, cache); err != nil {
		t.Fatalf("saveCLIStateCache failed: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat cache failed: %v", err)
	}
	if info.IsDir() {
		t.Fatal("cache path is a directory")
	}

	loaded, err := loadCLIStateCache(path)
	if err != nil {
		t.Fatalf("loadCLIStateCache failed: %v", err)
	}
	if loaded.HistoryID != "history-1" {
		t.Fatalf("HistoryID = %q, want history-1", loaded.HistoryID)
	}
	if loaded.ServerIndex != 42 {
		t.Fatalf("ServerIndex = %d, want 42", loaded.ServerIndex)
	}
	if loaded.State.Tasks["task-1"].Title != "Cached Task" {
		t.Fatalf("task title = %q, want Cached Task", loaded.State.Tasks["task-1"].Title)
	}
	if loaded.State.Areas["area-1"].Title != "Cached Area" {
		t.Fatalf("area title = %q, want Cached Area", loaded.State.Areas["area-1"].Title)
	}
}

func TestCLIStateCacheNormalizesEmptyState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	cache := &cliStateCache{
		HistoryID:   "history-1",
		ServerIndex: 7,
		State:       &memory.State{},
	}
	if err := saveCLIStateCache(path, cache); err != nil {
		t.Fatalf("saveCLIStateCache failed: %v", err)
	}

	loaded, err := loadCLIStateCache(path)
	if err != nil {
		t.Fatalf("loadCLIStateCache failed: %v", err)
	}
	if loaded.State.Tasks == nil {
		t.Fatal("Tasks map was not initialized")
	}
	if loaded.State.Areas == nil {
		t.Fatal("Areas map was not initialized")
	}
	if loaded.State.Tags == nil {
		t.Fatal("Tags map was not initialized")
	}
	if loaded.State.CheckListItems == nil {
		t.Fatal("CheckListItems map was not initialized")
	}
}

func testStateForListFilters() *memory.State {
	state := memory.NewState()
	today := time.Unix(todayMidnightUTC(), 0).UTC()
	tomorrow := today.Add(24 * time.Hour)

	state.Areas["area-1"] = &thingscloud.Area{UUID: "area-1", Title: "Work"}
	state.Tasks["project-1"] = &thingscloud.Task{
		UUID:  "project-1",
		Title: "Project Alpha",
		Type:  thingscloud.TaskTypeProject,
	}
	state.Tasks["inbox-1"] = &thingscloud.Task{
		UUID:     "inbox-1",
		Title:    "Inbox Task",
		Schedule: thingscloud.TaskScheduleInbox,
	}
	state.Tasks["today-1"] = &thingscloud.Task{
		UUID:          "today-1",
		Title:         "Today Task",
		Schedule:      thingscloud.TaskScheduleAnytime,
		ScheduledDate: &today,
	}
	state.Tasks["anytime-1"] = &thingscloud.Task{
		UUID:     "anytime-1",
		Title:    "Anytime Task",
		Schedule: thingscloud.TaskScheduleAnytime,
	}
	state.Tasks["someday-1"] = &thingscloud.Task{
		UUID:     "someday-1",
		Title:    "Someday Task",
		Schedule: thingscloud.TaskScheduleSomeday,
	}
	state.Tasks["upcoming-1"] = &thingscloud.Task{
		UUID:          "upcoming-1",
		Title:         "Upcoming Task",
		Note:          "needle in note",
		Schedule:      thingscloud.TaskScheduleSomeday,
		ScheduledDate: &tomorrow,
	}
	state.Tasks["project-task-1"] = &thingscloud.Task{
		UUID:          "project-task-1",
		Title:         "Project Task",
		Schedule:      thingscloud.TaskScheduleAnytime,
		ParentTaskIDs: []string{"project-1"},
	}
	state.Tasks["area-task-1"] = &thingscloud.Task{
		UUID:     "area-task-1",
		Title:    "Area Task",
		Schedule: thingscloud.TaskScheduleAnytime,
		AreaIDs:  []string{"area-1"},
	}
	state.Tasks["completed-1"] = &thingscloud.Task{
		UUID:     "completed-1",
		Title:    "Completed Task",
		Schedule: thingscloud.TaskScheduleAnytime,
		Status:   thingscloud.TaskStatusCompleted,
	}
	state.Tasks["trashed-1"] = &thingscloud.Task{
		UUID:     "trashed-1",
		Title:    "Trashed Task",
		Schedule: thingscloud.TaskScheduleAnytime,
		InTrash:  true,
	}
	return state
}

func outputUUIDs(tasks []TaskOutput) []string {
	uuids := make([]string, len(tasks))
	for i, task := range tasks {
		uuids[i] = task.UUID
	}
	return uuids
}

func requireUUIDs(t *testing.T, tasks []TaskOutput, want ...string) {
	t.Helper()
	got := outputUUIDs(tasks)
	if len(got) != len(want) {
		t.Fatalf("uuids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("uuids = %v, want %v", got, want)
		}
	}
}

func TestListTasksLocationFilters(t *testing.T) {
	state := testStateForListFilters()

	requireUUIDs(t, listTasks(state, map[string]string{"today": "true"}), "today-1")
	requireUUIDs(t, listTasks(state, map[string]string{"inbox": "true"}), "inbox-1")
	requireUUIDs(t, listTasks(state, map[string]string{"someday": "true"}), "someday-1")
	requireUUIDs(t, listTasks(state, map[string]string{"upcoming": "true"}), "upcoming-1")

	anytime := outputUUIDs(listTasks(state, map[string]string{"anytime": "true"}))
	wantAnytime := []string{"anytime-1", "area-task-1", "project-task-1"}
	if len(anytime) != len(wantAnytime) {
		t.Fatalf("anytime = %v, want %v", anytime, wantAnytime)
	}
	for i := range wantAnytime {
		if anytime[i] != wantAnytime[i] {
			t.Fatalf("anytime = %v, want %v", anytime, wantAnytime)
		}
	}
}

func TestTodayCarriedOverAndOrdered(t *testing.T) {
	state := memory.NewState()
	yesterday := time.Unix(todayMidnightUTC()-86400, 0).UTC()
	for _, id := range []string{"later", "earlier", "heading", "project", "cancelled", "closed", "trash", "deferred", "inbox"} {
		state.Tasks[id] = &thingscloud.Task{UUID: id, Title: id, Schedule: 1, ScheduledDate: &yesterday}
	}
	state.Tasks["heading"].Type = 2
	state.Tasks["project"].Type = 1
	state.Tasks["cancelled"].Status = 2
	state.Tasks["closed"].Status = 3
	state.Tasks["trash"].InTrash = true
	state.Tasks["deferred"].Schedule = 2
	state.Tasks["inbox"].Schedule = 0
	state.Tasks["later"].TodayIndex = -1
	requireUUIDs(t, listTasks(state, map[string]string{"today": "true"}), "later", "earlier")
}

func TestListTasksSearchAndContainerFilters(t *testing.T) {
	state := testStateForListFilters()

	requireUUIDs(t, listTasks(state, map[string]string{"search": "needle"}), "upcoming-1")
	requireUUIDs(t, listTasks(state, map[string]string{"search": "project"}), "project-task-1")
	requireUUIDs(t, listTasks(state, map[string]string{"area": "Work"}), "area-task-1")
	requireUUIDs(t, listTasks(state, map[string]string{"project": "Project Alpha"}), "project-task-1")
}

func TestReadViews(t *testing.T) {
	state := testStateForListFilters()
	views, err := readViews(state, "today,inbox,completed", map[string]string{"since": "2026-01-01", "completed-limit": "1"})
	if err != nil {
		t.Fatal(err)
	}
	requireUUIDs(t, views["today"].([]TaskOutput), "today-1")
	requireUUIDs(t, views["inbox"].([]TaskOutput), "inbox-1")
	if b, err := json.Marshal(views["completed"]); err != nil || string(b) != "[]" {
		t.Fatalf("no completion evidence: %s %v", b, err)
	}
	if _, err := readViews(state, "today,invalid", nil); err == nil {
		t.Fatal("invalid view accepted")
	}
}

func TestCompletedTasksIncludeCompletionEvidenceAndMetadata(t *testing.T) {
	state := testStateForListFilters()
	completedAt := time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)
	modifiedAt := completedAt.Add(5 * time.Minute)
	state.Tasks["completed-1"].CompletionDate = &completedAt
	state.Tasks["completed-1"].ModificationDate = &modifiedAt
	state.Tasks["completed-1"].AreaIDs = []string{"area-1"}
	state.Tasks["completed-1"].ParentTaskIDs = []string{"project-1"}
	state.Tasks["completed-1"].TagIDs = []string{"tag-1"}

	got := completedTasks(state, map[string]string{"since": "2026-05-20T00:00:00Z"})
	if len(got) != 1 {
		t.Fatalf("len(completed) = %d, want 1: %#v", len(got), got)
	}
	task := got[0]
	if task.UUID != "completed-1" {
		t.Fatalf("UUID = %q, want completed-1", task.UUID)
	}
	if task.CompletedAt == nil || *task.CompletedAt != "2026-05-20T12:00:00Z" {
		t.Fatalf("CompletedAt = %v, want 2026-05-20T12:00:00Z", task.CompletedAt)
	}
	if len(task.AreaTitles) != 1 || task.AreaTitles[0] != "Work" {
		t.Fatalf("AreaTitles = %v, want [Work]", task.AreaTitles)
	}
	if len(task.ProjectTitles) != 1 || task.ProjectTitles[0] != "Project Alpha" {
		t.Fatalf("ProjectTitles = %v, want [Project Alpha]", task.ProjectTitles)
	}
	if len(task.TagIDs) != 1 || task.TagIDs[0] != "tag-1" {
		t.Fatalf("TagIDs = %v, want [tag-1]", task.TagIDs)
	}
}

func TestCompletedLimitSkipsTrashedEvidence(t *testing.T) {
	state := testStateForListFilters()
	at := time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)
	later := at.Add(time.Hour)
	state.Tasks["completed-1"].CompletionDate = &at
	state.Tasks["trashed-1"].CompletionDate = &later
	state.Tasks["trashed-1"].Status = thingscloud.TaskStatusCompleted
	views, err := readViews(state, "completed,logbook", map[string]string{"since": "2026-05-20", "completed-limit": "1"})
	if err != nil {
		t.Fatal(err)
	}
	for name, result := range views {
		got := result.([]CompletedTaskOutput)
		if len(got) != 1 || got[0].UUID != "completed-1" || got[0].Status != "completed" {
			t.Fatalf("%s: wrong completion evidence: %#v", name, got)
		}
	}
}

func TestCompletedTasksSinceFiltersByCompletionTime(t *testing.T) {
	state := testStateForListFilters()
	completedAt := time.Date(2026, 5, 19, 12, 0, 0, 0, time.UTC)
	state.Tasks["completed-1"].CompletionDate = &completedAt

	got := completedTasks(state, map[string]string{"since": "2026-05-20T00:00:00Z"})
	if len(got) != 0 {
		t.Fatalf("len(completed) = %d, want 0: %#v", len(got), got)
	}
}

func TestDiscardUnsupportedOrMissingProjection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.json")
	for _, body := range []string{`{"version":1,"serverIndex":10,"state":{}}`, `{"version":2,"serverIndex":10}`} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := loadCLIStateCache(path); err != nil || got != nil {
			t.Fatalf("invalid cache returned %+v, %v", got, err)
		}
	}
}
