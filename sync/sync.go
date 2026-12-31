// Package sync provides a persistent sync engine for Things Cloud.
// It stores state in SQLite and surfaces semantic change events.
package sync

import (
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"

	things "github.com/pdurlej/things-cloud-sdk"
	"github.com/pdurlej/things-cloud-sdk/internal/cloudid"
	_ "modernc.org/sqlite"
)

const (
	maxRetries    = 3
	retryBaseWait = 2 * time.Second
)

// dbExecutor is the interface for database operations (satisfied by *sql.DB and *sql.Tx)
type dbExecutor interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	Exec(query string, args ...any) (sql.Result, error)
}

// Syncer manages persistent sync with Things Cloud
type Syncer struct {
	rawDB   *sql.DB    // underlying connection for Close() and Begin()
	db      dbExecutor // current executor (db or tx)
	client  *things.Client
	history *things.History
	syncMu  sync.Mutex
	logFrom int // previous cursor during a projection rebuild
}

type syncOptions struct {
	skipServerIndexCheck bool
}

// Open creates or opens a sync database and connects to Things Cloud
func Open(dbPath string, client *things.Client) (*Syncer, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}

	// Enable WAL mode for better concurrent performance
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		db.Close()
		return nil, err
	}

	s := &Syncer{
		rawDB:  db,
		db:     db,
		client: client,
	}

	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}

	return s, nil
}

// Close closes the database connection
func (s *Syncer) Close() error {
	return s.rawDB.Close()
}

// isRetryableError returns true if the error is a temporary server error worth retrying.
func isRetryableError(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	return strings.Contains(errStr, "500") ||
		strings.Contains(errStr, "502") ||
		strings.Contains(errStr, "503") ||
		strings.Contains(errStr, "504")
}

// Sync fetches new items from Things Cloud, updates local state,
// and returns the list of changes in order
func (s *Syncer) Sync() ([]Change, error) {
	return s.syncWithOptions(syncOptions{})
}

// QuickSync fetches deltas from the persisted cursor without first querying
// the latest server index. It is useful for short-lived agents that already
// have a sync database and want the fewest cloud round trips.
func (s *Syncer) QuickSync() ([]Change, error) {
	return s.syncWithOptions(syncOptions{skipServerIndexCheck: true})
}

func (s *Syncer) syncWithOptions(opts syncOptions) ([]Change, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	// Get current sync state first
	storedHistoryID, startIndex, err := s.getSyncState()
	if err != nil {
		return nil, err
	}

	// Reuse stored history ID if available (avoids extra /account call)
	// Things.app does this - it goes straight to /items with the stored history ID
	if s.history == nil {
		if storedHistoryID != "" {
			// Use stored history ID directly - no network call needed
			s.history = s.client.HistoryWithID(storedHistoryID)
		} else {
			// First sync - need to fetch history ID from server
			var h *things.History
			var err error
			for attempt := 0; attempt < maxRetries; attempt++ {
				h, err = s.client.OwnHistory()
				if err == nil {
					break
				}
				if !isRetryableError(err) {
					return nil, err
				}
				time.Sleep(retryBaseWait * time.Duration(1<<attempt))
			}
			if err != nil {
				return nil, err
			}
			s.history = h
		}
	}

	var rebuild bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sync_state WHERE needs_replay=1)").Scan(&rebuild); err != nil {
		return nil, err
	}
	if storedHistoryID != "" && storedHistoryID != s.history.ID {
		return nil, errors.New("stored history differs from the active history")
	}
	if !opts.skipServerIndexCheck {
		serverIndex, err := s.getServerIndex()
		if err != nil {
			return nil, err
		}
		if startIndex > serverIndex {
			return nil, errors.New("server cursor is behind local history")
		}
		if startIndex == serverIndex && !rebuild {
			return nil, nil
		}
	}

	// Commit the projection, change log and cursor together, even across pages.
	tx, err := s.rawDB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	batch := &Syncer{db: tx, history: s.history, client: s.client}
	if rebuild {
		batch.logFrom, startIndex = startIndex, 0
		if _, err = tx.Exec(`DELETE FROM task_tags; DELETE FROM area_tags; DELETE FROM checklist_items;
   DELETE FROM tasks; DELETE FROM areas; DELETE FROM tags;`); err != nil {
			return nil, err
		}
	}

	// Fetch items from server
	var allChanges []Change
	hasMore := true

	for hasMore {
		// Fetch with retry for transient errors
		var items []things.Item
		var more bool
		var fetchErr error
		for attempt := 0; attempt < maxRetries; attempt++ {
			items, more, fetchErr = s.history.Items(things.ItemsOptions{StartIndex: startIndex})
			if fetchErr == nil {
				break
			}
			if !isRetryableError(fetchErr) {
				return nil, fetchErr
			}
			time.Sleep(retryBaseWait * time.Duration(1<<attempt))
		}
		if fetchErr != nil {
			return nil, fetchErr
		}

		if s.history.LoadedServerIndex > s.history.LatestServerIndex || s.history.LatestServerIndex < batch.logFrom {
			return nil, errors.New("server cursor is behind local history")
		}
		// No items returned means we're caught up
		if len(items) == 0 {
			break
		}

		// Process each item
		changes, err := batch.processItems(items, startIndex)
		if err != nil {
			return nil, err
		}
		allChanges = append(allChanges, changes...)

		// Use loaded server item-batches as the next start position.
		// The expanded item count can differ from the server batch count.
		startIndex = s.history.LoadedServerIndex
		hasMore = more
	}

	// Save sync state
	if err := batch.saveSyncState(s.history.ID, s.history.LatestServerIndex); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return allChanges, nil
}

// LastSyncedIndex returns the server index we've synced up to
func (s *Syncer) LastSyncedIndex() int {
	_, idx, _ := s.getSyncState()
	return idx
}

// ChangesSince returns changes that occurred after the given timestamp
func (s *Syncer) ChangesSince(timestamp time.Time) ([]Change, error) {
	return s.queryChanges("synced_at > ?", timestamp.Unix())
}

// ChangesSinceIndex returns changes that occurred after the given server index.
func (s *Syncer) ChangesSinceIndex(serverIndex int) ([]Change, error) {
	return s.queryChanges("server_index > ?", serverIndex)
}

// Use the original key too for reads before an upgraded database first syncs.
const entityFilter = `entity_uuid IN (SELECT ?1 UNION ALL SELECT ?2 UNION ALL
 SELECT old_id FROM legacy_ids WHERE current_id = ?2)`

// ChangesForEntity accepts both pre-migration UUIDs and current identifiers.
func (s *Syncer) ChangesForEntity(id string) ([]Change, error) {
	return s.queryChanges(entityFilter, id, cloudid.Canonical(id))
}

// TaskMoveCount counts reschedules without loading every historical task and tag.
func (s *Syncer) TaskMoveCount(id string) (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT count(*) FROM change_log WHERE entity_type='Task'
  AND change_type GLOB 'TaskMovedTo*' AND `+entityFilter, id, cloudid.Canonical(id)).Scan(&count)
	return count, err
}

func (s *Syncer) queryChanges(where string, args ...any) ([]Change, error) {
	rows, err := s.db.Query(`
  SELECT server_index, synced_at, change_type, entity_type, COALESCE(current_id,entity_uuid), payload
  FROM change_log LEFT JOIN legacy_ids ON old_id = entity_uuid
  WHERE `+where+" ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var changes []Change
	for rows.Next() {
		var serverIndex int
		var syncedAt int64
		var changeType, entityType, entityUUID string
		var payload sql.NullString
		if err := rows.Scan(&serverIndex, &syncedAt, &changeType, &entityType, &entityUUID, &payload); err != nil {
			return nil, err
		}

		base := baseChange{
			serverIndex: serverIndex,
			timestamp:   time.Unix(syncedAt, 0),
		}

		change, err := s.rehydrateLoggedChange(base, changeType, entityType, entityUUID, payload.String)
		if err != nil {
			return nil, err
		}
		changes = append(changes, change)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return changes, nil
}

// getServerIndex fetches the latest server index from Things Cloud.
// This is used to pre-check before fetching items to avoid 500 errors
// when our stored cursor is ahead of the server's current-item-index.
func (s *Syncer) getServerIndex() (int, error) {
	h, err := s.client.History(s.history.ID)
	if err != nil {
		return 0, err
	}
	return h.LatestServerIndex, nil
}
