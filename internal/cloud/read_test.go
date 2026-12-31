package cloud

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	things "github.com/pdurlej/things-cloud-sdk"
	"github.com/pdurlej/things-cloud-sdk/state/memory"
)

func TestSnapshotResetAndFailures(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		version     int
		history     string
		fail        bool
	}{
		{"old format", "", 0, "account", false},
		{"other account", "", Version, "old", false},
		{"cursor rollback", `{"items":[],"current-item-index":1}`, Version, "account", false},
		{"server rejects old cursor", "reject", Version, "account", false},
		{"no progress", `{"items":[],"current-item-index":10}`, Version, "account", true},
		{"bad tombstone", `{"items":[{"x":{"e":"Tombstone2","p":{"dloid":"stale","dld":"bad"}}}],"current-item-index":10}`, Version, "account", true},
		{"bad page", `{"items":[{"x":{"e":"Task7","p":{"sr":"bad"}}}],"current-item-index":10}`, Version, "account", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/version/1/history/account" {
					if tc.reply == "reject" {
						fmt.Fprint(w, `{"latest-server-index":1}`)
					} else {
						fmt.Fprint(w, `{"latest-server-index":10}`)
					}
					return
				}
				switch r.URL.Query().Get("start-index") {
				case "0":
					fmt.Fprint(w, `{"items":[{"new":{"e":"Task7","p":{"tt":"Fresh"}}}],"current-item-index":1}`)
				case "9":
					if tc.reply == "" {
						t.Error("wrong cache reused")
					}
					if tc.reply == "reject" {
						w.WriteHeader(500)
					} else {
						fmt.Fprint(w, tc.reply)
					}
				default:
					t.Errorf("unexpected request %s", r.URL)
					w.WriteHeader(500)
				}
			}))
			defer server.Close()
			s := Snapshot{Version: tc.version, HistoryID: tc.history, ServerIndex: 9, State: memory.NewState()}
			s.State.Tasks["stale"] = &things.Task{}
			changed, err := s.Refresh(things.New(server.URL, "", "").HistoryWithID("account"))
			if tc.fail {
				if err == nil || s.State != nil || changed {
					t.Fatalf("exposed stale or incomplete state: %+v %v", s, err)
				}
			} else if err != nil || !changed || s.ServerIndex != 1 || s.State.Tasks["new"] == nil || s.State.Tasks["stale"] != nil {
				t.Fatalf("did not rebuild cleanly: %+v %v", s, err)
			}
		})
	}
}
