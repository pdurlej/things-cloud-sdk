package sync

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	things "github.com/pdurlej/things-cloud-sdk"
)

func TestTodayKeepsGroupingAndOrderAcrossRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.processItems([]things.Item{
		{UUID: "prefs", Kind: "Settings4", P: json.RawMessage(`{"grpt":true}`)},
		{UUID: "z", Kind: "Area2", P: json.RawMessage(`{"ix":-3}`)},
		{UUID: "project", Kind: "Task7", P: json.RawMessage(`{"tp":1,"ar":["z"]}`)},
		{UUID: "heading", Kind: "Task7", P: json.RawMessage(`{"tp":2,"pr":["project"]}`)},
		{UUID: "closed", Kind: "Task7", P: json.RawMessage(`{"tp":1,"ss":3}`)},
		{UUID: "hidden", Kind: "Task7", P: json.RawMessage(`{"pr":["closed"],"st":1,"sr":172800}`)},
		{UUID: "inside", Kind: "Task7", P: json.RawMessage(`{"agr":["heading"],"st":1,"sr":172800}`)},
		{UUID: "area", Kind: "Task7", P: json.RawMessage(`{"ar":["a"],"st":1,"sr":259200}`)},
		{UUID: "carried", Kind: "Task7", P: json.RawMessage(`{"st":1,"sr":86400,"tir":259200}`)},
		{UUID: "plain", Kind: "Task7", P: json.RawMessage(`{"st":1,"sr":172800}`)},
		{UUID: "evening", Kind: "Task7", P: json.RawMessage(`{"st":1,"sr":345600,"sb":1}`)},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.saveSyncState("history", 10); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.State().TasksInToday(QueryOpts{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, item := range got {
		ids = append(ids, item.UUID)
	}
	want := []string{"carried", "plain", "inside", "area", "evening"}
	if !slices.Equal(ids, want) {
		t.Fatalf("today = %v, want %v", ids, want)
	}
}

func TestV2ReplayPreservesChangesAndRollsBackOnFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(schema + `
  INSERT INTO schema_version VALUES (2);
  INSERT INTO sync_state (id,history_id,server_index) VALUES (1,'history',1);
  INSERT INTO tasks (uuid,title) VALUES ('old','old');
  INSERT INTO change_log (server_index,synced_at,change_type,entity_type,entity_uuid)
   VALUES (0,1,'TaskCreated','Task','12345678-9ABC-4DEF-8123-456789ABCDEF');`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	// The second page fails once. No part of the old projection may disappear.
	var attempt int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("start-index") {
		case "0":
			attempt++
			fmt.Fprint(w, `{"items":[{"12345678-9ABC-4DEF-8123-456789ABCDEF":{"e":"Task4","p":{"st":1,"sr":86400}}}],"current-item-index":2}`)
		case "1":
			if attempt == 1 {
				http.Error(w, "bad page", 400)
				return
			}
			fmt.Fprint(w, `{"items":[{"RNztqa1zyS2gicfX81BpZZ":{"e":"Task5","t":1,"p":{"ss":3}}}],"current-item-index":2}`)
		case "2":
			fmt.Fprint(w, `{"items":[],"current-item-index":2}`)
		default:
			http.Error(w, "unexpected page", 400)
		}
	}))
	defer server.Close()
	s, err := Open(path, things.New(server.URL, "user", "test"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.QuickSync(); err == nil {
		t.Fatal("expected second page failure")
	}
	if old, err := s.State().Task("old"); err != nil || old == nil || s.LastSyncedIndex() != 1 {
		t.Fatal("failed replay damaged previous state")
	}
	changes, err := s.QuickSync()
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes %d, err %v", len(changes), err)
	}
	if old, err := s.State().Task("old"); err != nil || old != nil {
		t.Fatal("old projection survived successful replay")
	}
	if today, err := s.State().TasksInToday(QueryOpts{}); err != nil || len(today) != 0 {
		t.Fatalf("today: %v, %v", today, err)
	}
	if _, err = s.QuickSync(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"12345678-9ABC-4DEF-8123-456789ABCDEF", "RNztqa1zyS2gicfX81BpZZ"} {
		events, err := s.ChangesForEntity(id)
		if err != nil || len(events) != 2 {
			t.Fatalf("history for %s: %v, %v", id, events, err)
		}
		if _, ok := events[0].(TaskCreated); !ok {
			t.Fatalf("legacy creation became %T", events[0])
		}
		if _, ok := events[1].(TaskCompleted); !ok {
			t.Fatalf("completion became %T", events[1])
		}
		if item, err := s.State().Task(id); err != nil || item == nil || item.Status != things.TaskStatusCompleted {
			t.Fatalf("lookup by %s failed: %v", id, err)
		}
	}
	var n int
	if err = s.db.QueryRow("SELECT count(*) FROM change_log").Scan(&n); err != nil || n != 2 {
		t.Fatalf("lost or duplicated history: %d, %v", n, err)
	}

	if _, err = s.db.Exec(`INSERT INTO change_log (server_index,synced_at,change_type,entity_type,entity_uuid)
 VALUES (0,1,'TaskMovedToToday','Task','12345678-9ABC-4DEF-8123-456789ABCDEF'),
 (1,1,'TaskMovedToAnytime','Task','RNztqa1zyS2gicfX81BpZZ'),(1,1,'TaskMovedToToday','Task','other')`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"12345678-9ABC-4DEF-8123-456789ABCDEF", "RNztqa1zyS2gicfX81BpZZ"} {
		if got, err := s.TaskMoveCount(id); err != nil || got != 2 {
			t.Fatalf("move count: %d, %v", got, err)
		}
	}
}
