// Package tasks projects Things history into read models shared by the SDK clients.
package tasks

import (
	"encoding/json"
	"time"

	things "github.com/pdurlej/things-cloud-sdk"
	"github.com/pdurlej/things-cloud-sdk/internal/cloudid"
)

// Apply decodes a sparse change. Unmarshal keeps omitted fields, while an
// explicit null clears the previous date or alarm. Never alias mutable data
// from old: the persistent sync engine compares it with the result.
func Apply(old *things.Task, item things.Item) (*things.Task, error) {
	t := &things.Task{Schedule: things.TaskScheduleAnytime}
	if old != nil && item.Action != things.ItemActionCreated {
		*t = *old
	}
	t.UUID = item.UUID
	p := things.TaskActionItemPayload{
		Title: &t.Title, Type: &t.Type, Status: &t.Status, Schedule: &t.Schedule,
		Index: &t.Index, TaskIndex: &t.TodayIndex, DueOrder: &t.DueOrder,
		InTrash: &t.InTrash, SubtaskBehavior: &t.StartBucket,
		ScheduledDate: stamp(t.ScheduledDate), DeadlineDate: stamp(t.DeadlineDate),
		CompletionDate: stamp(t.CompletionDate), ModificationDate: stamp(t.ModificationDate),
		TaskIR: stamp(t.TodayIndexReferenceDate), AlarmTimeOffset: copyOf(t.AlarmTimeOffset),
	}
	if err := json.Unmarshal(item.P, &p); err != nil {
		return nil, err
	}
	if p.CreationDate != nil {
		t.CreationDate = time.Time(*p.CreationDate)
	}
	t.ModificationDate = (*time.Time)(p.ModificationDate)
	t.ScheduledDate = (*time.Time)(p.ScheduledDate)
	t.DeadlineDate = (*time.Time)(p.DeadlineDate)
	t.CompletionDate = (*time.Time)(p.CompletionDate)
	t.TodayIndexReferenceDate = (*time.Time)(p.TaskIR)
	t.AlarmTimeOffset = p.AlarmTimeOffset
	if p.AreaIDs != nil {
		t.AreaIDs = cloudid.IDs(*p.AreaIDs)
	}
	if p.ActionGroupIDs != nil {
		t.ActionGroupIDs = cloudid.IDs(*p.ActionGroupIDs)
	}
	if p.ParentTaskIDs != nil {
		t.ParentTaskIDs = cloudid.IDs(*p.ParentTaskIDs)
	}
	if p.TagIDs != nil {
		t.TagIDs = cloudid.IDs(p.TagIDs)
	}
	if p.RecurrenceTaskIDs != nil {
		t.RecurrenceIDs = cloudid.IDs(*p.RecurrenceTaskIDs)
	}
	if p.DelegateIDs != nil {
		t.DelegateIDs = cloudid.IDs(*p.DelegateIDs)
	}
	if len(p.Note) != 0 {
		t.Note = note(t.Note, p.Note)
	}
	return t, nil
}

func stamp(t *time.Time) *things.Timestamp { return (*things.Timestamp)(copyOf(t)) }

func copyOf[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func note(old string, raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var n things.Note
	if json.Unmarshal(raw, &n) == nil {
		if n.Type == things.NoteTypeDelta {
			return things.ApplyPatches(old, n.Patches)
		}
		if n.Type == things.NoteTypeFullText || n.Value != "" {
			return n.Value
		}
	}
	return old
}
