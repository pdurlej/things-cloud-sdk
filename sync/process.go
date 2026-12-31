package sync

import (
	"encoding/json"
	"fmt"
	"time"

	things "github.com/pdurlej/things-cloud-sdk"
	"github.com/pdurlej/things-cloud-sdk/internal/cloudid"
	"github.com/pdurlej/things-cloud-sdk/internal/tasks"
)

// processItems runs inside the transaction that advances the cursor.
func (s *Syncer) processItems(items []things.Item, baseIndex int) ([]Change, error) {
	var allChanges []Change

	for i, item := range items {
		serverIndex := baseIndex + i
		if item.HasServerIndex {
			serverIndex = item.ServerIndex
		}
		ts := time.Now()

		changes, err := s.processItem(item, serverIndex, ts)
		if err != nil {
			return nil, fmt.Errorf("processing item %s: %w", item.UUID, err)
		}

		if serverIndex < s.logFrom {
			continue // Rebuilding an already logged portion of a v2 history.
		}
		for _, change := range changes {
			if err := s.logChange(serverIndex, change, string(item.P)); err != nil {
				return nil, fmt.Errorf("logging change: %w", err)
			}
		}
		allChanges = append(allChanges, changes...)
	}

	return allChanges, nil
}

// processItem routes an item to the correct handler based on its Kind.
func (s *Syncer) processItem(item things.Item, serverIndex int, ts time.Time) ([]Change, error) {
	id := cloudid.Canonical(item.UUID)
	if s.logFrom > 0 && id != item.UUID {
		// Keep the original v2 log intact. Map its keys in the replay transaction.
		if _, err := s.db.Exec("INSERT OR IGNORE INTO legacy_ids VALUES (?, ?)", item.UUID, id); err != nil {
			return nil, err
		}
	}
	item.UUID = id
	switch item.Kind {
	case things.ItemKindTask7, things.ItemKindTask, things.ItemKindTask5, things.ItemKindTask4, things.ItemKindTask3, things.ItemKindTask2, things.ItemKindTaskPlain:
		return s.processTaskItem(item, serverIndex, ts)
	case things.ItemKindArea, things.ItemKindArea3, things.ItemKindAreaPlain:
		return s.processAreaItem(item, serverIndex, ts)
	case things.ItemKindTag, things.ItemKindTag4, things.ItemKindTag2, things.ItemKindTagPlain:
		return s.processTagItem(item, serverIndex, ts)
	case things.ItemKindChecklistItem, things.ItemKindChecklistItem2, things.ItemKindChecklistItem3:
		return s.processChecklistItem(item, serverIndex, ts)
	case things.ItemKindTombstone:
		return s.processTombstone(item, serverIndex, ts)
	case "Settings", "Settings2", things.ItemKindSettings, "Settings4", "Settings5":
		var prefs things.Setting
		if json.Unmarshal(item.P, &prefs) != nil || prefs.GroupTodayByParent == nil {
			return nil, nil
		}
		_, err := s.db.Exec(`INSERT INTO sync_state (id, history_id, group_today_by_parent) VALUES (1, '', ?)
    ON CONFLICT(id) DO UPDATE SET group_today_by_parent=excluded.group_today_by_parent`, *prefs.GroupTodayByParent)
		return nil, err
	default:
		// Unknown item kind - create an UnknownChange
		return []Change{UnknownChange{
			baseChange: baseChange{serverIndex: serverIndex, timestamp: ts},
			entityType: string(item.Kind),
			entityUUID: item.UUID,
			Details:    fmt.Sprintf("unknown item kind: %s", item.Kind),
		}}, nil
	}
}

// processTaskItem handles task/project/heading items.
func (s *Syncer) processTaskItem(item things.Item, serverIndex int, ts time.Time) ([]Change, error) {
	// Get the old state
	old, err := s.getTask(item.UUID)
	if err != nil {
		return nil, fmt.Errorf("getting task %s: %w", item.UUID, err)
	}

	// Handle deletion
	if item.Action == things.ItemActionDeleted {
		if old != nil {
			if err := s.markTaskDeleted(item.UUID); err != nil {
				return nil, fmt.Errorf("marking task deleted: %w", err)
			}
		}
		return detectTaskChanges(old, nil, serverIndex, ts), nil
	}

	newTask, err := tasks.Apply(old, item)
	if err != nil {
		return nil, fmt.Errorf("unmarshaling task payload: %w", err)
	}

	// Save the new state
	if err := s.saveTask(newTask); err != nil {
		return nil, fmt.Errorf("saving task: %w", err)
	}

	// Detect and return changes
	return detectTaskChanges(old, newTask, serverIndex, ts), nil
}

// processAreaItem handles area items.
func (s *Syncer) processAreaItem(item things.Item, serverIndex int, ts time.Time) ([]Change, error) {
	// Get the old state
	old, err := s.getArea(item.UUID)
	if err != nil {
		return nil, fmt.Errorf("getting area %s: %w", item.UUID, err)
	}

	// Handle deletion
	if item.Action == things.ItemActionDeleted {
		if old != nil {
			if err := s.markAreaDeleted(item.UUID); err != nil {
				return nil, fmt.Errorf("marking area deleted: %w", err)
			}
		}
		return detectAreaChanges(old, nil, serverIndex, ts), nil
	}

	// Unmarshal the payload
	var payload things.AreaActionItemPayload
	if err := json.Unmarshal(item.P, &payload); err != nil {
		return nil, fmt.Errorf("unmarshaling area payload: %w", err)
	}

	// Build new state from old or create new
	newArea := &things.Area{UUID: item.UUID}
	if old != nil {
		// Copy old state
		*newArea = *old
	}

	// Apply payload fields
	if payload.IX != nil {
		newArea.Index = *payload.IX
	}
	if payload.Title != nil {
		newArea.Title = *payload.Title
	}

	// Save the new state
	if err := s.saveArea(newArea); err != nil {
		return nil, fmt.Errorf("saving area: %w", err)
	}

	// Detect and return changes
	return detectAreaChanges(old, newArea, serverIndex, ts), nil
}

// processTagItem handles tag items.
func (s *Syncer) processTagItem(item things.Item, serverIndex int, ts time.Time) ([]Change, error) {
	// Get the old state
	old, err := s.getTag(item.UUID)
	if err != nil {
		return nil, fmt.Errorf("getting tag %s: %w", item.UUID, err)
	}

	// Handle deletion
	if item.Action == things.ItemActionDeleted {
		if old != nil {
			if err := s.markTagDeleted(item.UUID); err != nil {
				return nil, fmt.Errorf("marking tag deleted: %w", err)
			}
		}
		return detectTagChanges(old, nil, serverIndex, ts), nil
	}

	// Unmarshal the payload
	var payload things.TagActionItemPayload
	if err := json.Unmarshal(item.P, &payload); err != nil {
		return nil, fmt.Errorf("unmarshaling tag payload: %w", err)
	}

	// Build new state from old or create new
	newTag := &things.Tag{UUID: item.UUID}
	if old != nil {
		// Copy old state
		newTag.Title = old.Title
		newTag.ShortHand = old.ShortHand
		newTag.ParentTagIDs = old.ParentTagIDs
	}

	// Apply payload fields
	if payload.Title != nil {
		newTag.Title = *payload.Title
	}
	if payload.ShortHand != nil {
		newTag.ShortHand = *payload.ShortHand
	}
	if payload.ParentTagIDs != nil {
		newTag.ParentTagIDs = cloudid.IDs(*payload.ParentTagIDs)
	}

	// Save the new state
	if err := s.saveTag(newTag); err != nil {
		return nil, fmt.Errorf("saving tag: %w", err)
	}

	// Detect and return changes
	return detectTagChanges(old, newTag, serverIndex, ts), nil
}

// processChecklistItem handles checklist items.
func (s *Syncer) processChecklistItem(item things.Item, serverIndex int, ts time.Time) ([]Change, error) {
	// Get the old state
	old, err := s.getChecklistItem(item.UUID)
	if err != nil {
		return nil, fmt.Errorf("getting checklist item %s: %w", item.UUID, err)
	}

	// Handle deletion
	if item.Action == things.ItemActionDeleted {
		if old != nil {
			if err := s.markChecklistItemDeleted(item.UUID); err != nil {
				return nil, fmt.Errorf("marking checklist item deleted: %w", err)
			}
		}
		return detectChecklistChanges(old, nil, nil, serverIndex, ts), nil
	}

	// Unmarshal the payload
	var payload things.CheckListActionItemPayload
	if err := json.Unmarshal(item.P, &payload); err != nil {
		return nil, fmt.Errorf("unmarshaling checklist payload: %w", err)
	}

	// Build new state from old or create new
	newItem := &things.CheckListItem{UUID: item.UUID}
	if old != nil {
		// Copy old state
		newItem.Title = old.Title
		newItem.Status = old.Status
		newItem.Index = old.Index
		newItem.CreationDate = old.CreationDate
		newItem.ModificationDate = old.ModificationDate
		newItem.CompletionDate = old.CompletionDate
		newItem.TaskIDs = old.TaskIDs
	}

	// Apply payload fields
	if payload.Title != nil {
		newItem.Title = *payload.Title
	}
	if payload.Status != nil {
		newItem.Status = *payload.Status
	}
	if payload.Index != nil {
		newItem.Index = *payload.Index
	}
	if payload.CreationDate != nil {
		newItem.CreationDate = *payload.CreationDate.Time()
	}
	if payload.ModificationDate != nil {
		newItem.ModificationDate = payload.ModificationDate.Time()
	}
	if payload.CompletionDate != nil {
		newItem.CompletionDate = payload.CompletionDate.Time()
	}
	if payload.TaskIDs != nil {
		newItem.TaskIDs = cloudid.IDs(*payload.TaskIDs)
	}

	// Get the parent task for context in changes (if available)
	var task *things.Task
	if len(newItem.TaskIDs) > 0 {
		task, _ = s.getTask(newItem.TaskIDs[0])
	}

	// Save the new state
	if err := s.saveChecklistItem(newItem); err != nil {
		return nil, fmt.Errorf("saving checklist item: %w", err)
	}

	// Detect and return changes
	return detectChecklistChanges(old, newItem, task, serverIndex, ts), nil
}

// processTombstone handles tombstone deletion records.
// Tombstones are used for permanent deletions in Things Cloud.
func (s *Syncer) processTombstone(item things.Item, serverIndex int, ts time.Time) ([]Change, error) {
	// Unmarshal the tombstone payload
	var payload things.TombstoneActionItemPayload
	if err := json.Unmarshal(item.P, &payload); err != nil {
		return nil, fmt.Errorf("unmarshaling tombstone payload: %w", err)
	}

	deletedUUID := cloudid.Canonical(payload.DeletedObjectID)
	var changes []Change

	// Try to find and delete the object in each table
	// Check if it's a task
	if task, _ := s.getTask(deletedUUID); task != nil {
		if err := s.markTaskDeleted(deletedUUID); err != nil {
			return nil, fmt.Errorf("marking task deleted via tombstone: %w", err)
		}
		changes = append(changes, detectTaskChanges(task, nil, serverIndex, ts)...)
		return changes, nil
	}

	// Check if it's an area
	if area, _ := s.getArea(deletedUUID); area != nil {
		if err := s.markAreaDeleted(deletedUUID); err != nil {
			return nil, fmt.Errorf("marking area deleted via tombstone: %w", err)
		}
		changes = append(changes, detectAreaChanges(area, nil, serverIndex, ts)...)
		return changes, nil
	}

	// Check if it's a tag
	if tag, _ := s.getTag(deletedUUID); tag != nil {
		if err := s.markTagDeleted(deletedUUID); err != nil {
			return nil, fmt.Errorf("marking tag deleted via tombstone: %w", err)
		}
		changes = append(changes, detectTagChanges(tag, nil, serverIndex, ts)...)
		return changes, nil
	}

	// Check if it's a checklist item
	if checklistItem, _ := s.getChecklistItem(deletedUUID); checklistItem != nil {
		if err := s.markChecklistItemDeleted(deletedUUID); err != nil {
			return nil, fmt.Errorf("marking checklist item deleted via tombstone: %w", err)
		}
		changes = append(changes, detectChecklistChanges(checklistItem, nil, nil, serverIndex, ts)...)
		return changes, nil
	}

	// Object not found - might have been deleted already or never synced
	return nil, nil
}
