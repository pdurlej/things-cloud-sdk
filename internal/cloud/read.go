// Package cloud shares authenticated history reads between the CLI and MCP.
package cloud

import (
	"fmt"
	"os"

	things "github.com/pdurlej/things-cloud-sdk"
	"github.com/pdurlej/things-cloud-sdk/internal/config"
	"github.com/pdurlej/things-cloud-sdk/state/memory"
)

func Connect() (*things.History, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	if cfg.Username == "" || cfg.Password == "" {
		return nil, fmt.Errorf("THINGS_USERNAME/THINGS_PASSWORD or config username/password are required")
	}
	c := things.New(things.APIEndpoint, cfg.Username, cfg.Password)
	c.Debug = os.Getenv("THINGS_DEBUG") != ""
	// OwnHistory already verifies the account.
	h, err := c.OwnHistory()
	if err != nil {
		return nil, fmt.Errorf("get history: %w", err)
	}
	if h.ID == "" {
		return nil, fmt.Errorf("missing Things history ID")
	}
	return h, nil
}

// Snapshot tracks the applied cursor separately from the write head.
type Snapshot struct {
	Version     int           `json:"version"`
	HistoryID   string        `json:"historyId"`
	ServerIndex int           `json:"serverIndex"`
	State       *memory.State `json:"state"`
}

// Old caches skipped task versions, date clears and identifier migrations.
const Version = 2

// Refresh always checks the server. An error discards partial progress so the
// next call cannot serve it or apply a note delta twice.
func (s *Snapshot) Refresh(h *things.History) (bool, error) {
	changed := false
	if s.Version != Version || s.HistoryID != h.ID || s.ServerIndex < 0 || s.State == nil {
		*s = Snapshot{Version: Version, HistoryID: h.ID, State: memory.NewState()}
		changed = true
	}
	canReset := s.ServerIndex > 0
	for {
		start := s.ServerIndex
		items, more, err := h.Items(things.ItemsOptions{StartIndex: start})
		// A server may return HTTP 500 for an out-of-range cursor.
		reset := err == nil && h.LatestServerIndex < start
		if err != nil && canReset {
			head, e := h.Client.History(h.ID)
			reset = e == nil && head.LatestServerIndex < start
		}
		if canReset && reset {
			s.State = memory.NewState()
			s.ServerIndex = 0
			changed = true
			canReset = false
			continue
		}
		canReset = false
		if err != nil {
			*s = Snapshot{}
			return false, fmt.Errorf("fetch items: %w", err)
		}
		if h.LoadedServerIndex > h.LatestServerIndex {
			*s = Snapshot{}
			return false, fmt.Errorf("invalid history page beyond server index")
		}
		if err := s.State.Update(items...); err != nil {
			*s = Snapshot{}
			return false, fmt.Errorf("update state: %w", err)
		}
		s.ServerIndex = h.LoadedServerIndex
		changed = changed || s.ServerIndex != start
		if !more {
			return changed, nil
		}
	}
}
