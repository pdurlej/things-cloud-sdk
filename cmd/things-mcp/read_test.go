package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	things "github.com/pdurlej/things-cloud-sdk"
)

func TestListTasksAppliesDeltasAfterReadAndWrite(t *testing.T) {
	pages := []struct{ start, body string }{
		{"0", `{"items":[{"x":{"e":"Task4","t":0,"p":{"st":1,"sr":172800,"tt":"Carry"}},"y":{"e":"Task6","t":0,"p":{"st":1,"sr":86400,"tt":"Later"}}}],"current-item-index":2}`},
		{"1", `{"items":[{"y":{"e":"Task7","t":1,"p":{"ss":2}}}],"current-item-index":2}`},
		{"2", `{"items":[],"current-item-index":2}`},
		{"2", `{"items":[{"x":{"e":"Task7","t":1,"p":{"sr":null}}}],"current-item-index":3}`},
	}
	var call atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(call.Add(1)) - 1
		if i >= len(pages) || r.Method != "GET" || r.URL.Query().Get("start-index") != pages[i].start {
			t.Errorf("unexpected request %d: %s", i, r.URL)
			w.WriteHeader(500)
			return
		}
		fmt.Fprint(w, pages[i].body)
	}))
	defer server.Close()
	s := mcpServer{history: things.New(server.URL, "", "").HistoryWithID("account")}
	for i := range 3 {
		if i == 2 {
			// Simulate a write ahead of the applied cursor.
			s.history.LatestServerIndex = 3
		}
		r, err := s.listTasks("today", "", 0)
		if err != nil || r.IsError {
			t.Fatalf("request %d failed: %v %+v", i, err, r)
		}
		if i == 2 {
			if r.Content[0].Text != "[]" {
				t.Fatalf("empty list should be [], got %s", r.Content[0].Text)
			}
			continue
		}
		tasks, ok := r.StructuredContent.([]simpleTask)
		if !ok || len(tasks) != 1 || tasks[0].UUID != "x" || tasks[0].View != "today" {
			t.Fatalf("wrong Today: %#v", r.StructuredContent)
		}
	}
	if call.Load() != 4 {
		t.Fatalf("unexpected fetch count %d", call.Load())
	}
}
