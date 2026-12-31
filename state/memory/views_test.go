package memory

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	things "github.com/pdurlej/things-cloud-sdk"
)

func TestTodayReplaysMixedHistory(t *testing.T) {
	// Synthetic IDs. The completion uses the compact ID of the old task.
	const legacy = "12345678-9ABC-4DEF-8123-456789ABCDEF"
	const compact = "RNztqa1zyS2gicfX81BpZZ"
	s := NewState()
	event := func(id string, kind things.ItemKind, action things.ItemAction, payload string) {
		t.Helper()
		if err := s.Update(things.Item{UUID: id, Kind: kind, Action: action, P: json.RawMessage(payload)}); err != nil {
			t.Fatal(err)
		}
	}
	event(legacy, "Task4", 0, `{"sr":86400,"st":1}`)
	event(compact, "Task6", 1, `{"ss":3}`)
	event("completed", "Task4", 0, `{"st":1,"sr":86400}`)
	event("completed", "Task5", 1, `{"ss":3}`)
	event("area", "Area2", 0, `{"ix":-3}`)
	event("project", "Task6", 0, `{"tp":1,"ar":["area"]}`)
	event("ACTIONGROUP-"+legacy, "Task4", 0, `{"tp":2,"pr":["project"]}`)
	event("inside", "Task7", 0, `{"agr":["ByPs6DTJfpkeZV8qe1Zcpg"],"st":1,"sr":345600}`)
	event("carried", "Task2", 0, `{"st":1,"sr":86400,"tir":172800,"ti":1}`)
	event("cleared", "Task3", 0, `{"st":1,"sr":86400,"tir":86400}`)
	event("cleared", "Task7", 1, `{"sr":null}`)
	event("empty-title", "Task7", 0, `{"st":1,"sr":172800,"ti":0,"tt":""}`)
	event("evening", "Task7", 0, `{"st":1,"sr":345600,"ti":-1,"sb":1}`)
	event("deadline", "Task7", 0, `{"st":1,"dd":259200}`)
	event("future", "Task7", 0, `{"st":1,"sr":432000}`)
	if s.Tasks[legacy] != nil || s.Tasks[compact].Status != things.TaskStatusCompleted {
		t.Fatal("split legacy create and later completion")
	}
	check := func(want ...string) {
		t.Helper()
		now := time.Date(1970, 1, 5, 0, 10, 0, 0, time.FixedZone("east", 7200))
		var got []string
		for _, task := range s.Active("today", "", now) {
			got = append(got, task.UUID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("today: %v, want %v", got, want)
		}
	}
	check("inside", "deadline", "empty-title", "carried", "evening")
	event("prefs", "Settings4", 1, `{"grpt":true}`)
	check("deadline", "empty-title", "carried", "inside", "evening")
	event("project", "Task7", 1, `{"tr":true}`)
	check("deadline", "empty-title", "carried", "evening")
}

func TestTodayUsesLocalCalendarNotUTCClock(t *testing.T) {
	s := NewState()
	date := time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC)
	s.Tasks["t"] = &things.Task{UUID: "t", Schedule: 1, ScheduledDate: &date}
	for _, tc := range []struct{ hour, offset, count int }{
		{0, -7, 0}, {-1, 2, 1}, {0, 0, 1}, {24, -7, 1},
	} {
		now := date.Add(time.Duration(tc.hour) * time.Hour).In(time.FixedZone("user", tc.offset*3600))
		if got := len(s.Active("today", "", now)); got != tc.count {
			t.Errorf("%v: got %d tasks, want %d", now, got, tc.count)
		}
	}
}

func TestUndatedListsExcludeScheduledItems(t *testing.T) {
	s := NewState()
	past, future := time.Unix(86400, 0), time.Unix(345600, 0)
	s.Tasks["old"] = &things.Task{Schedule: 2, ScheduledDate: &past}
	s.Tasks["future"] = &things.Task{Schedule: 1, ScheduledDate: &future}
	now := time.Unix(172800, 0).UTC()
	for _, v := range []string{"today", "anytime", "someday", "upcoming"} {
		if got := s.Active(v, "", now); len(got) != 0 {
			t.Errorf("%s unexpectedly includes %v", v, got)
		}
	}
}
