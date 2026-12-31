package memory

import (
	"cmp"
	"slices"
	"strings"
	"time"

	things "github.com/pdurlej/things-cloud-sdk"
	"github.com/pdurlej/things-cloud-sdk/internal/tasks"
)

// Active returns the same ordered to-dos to both the CLI and the MCP server.
func (s *State) Active(view, query string, now time.Time) []*things.Task {
	tomorrow := tasks.Tomorrow(now)
	query = strings.ToLower(strings.TrimSpace(query))
	var result []*things.Task
	for _, t := range s.Tasks {
		if t.Type != things.TaskTypeTask || t.Status != things.TaskStatusPending || t.InTrash {
			continue
		}
		switch view {
		case "all":
		case "anytime":
			if t.Schedule != things.TaskScheduleAnytime || t.ScheduledDate != nil {
				continue
			}
		case "someday":
			if t.Schedule != things.TaskScheduleSomeday || t.ScheduledDate != nil {
				continue
			}
		default:
			if tasks.View(t, tomorrow) != view {
				continue
			}
		}
		if query != "" && !strings.Contains(strings.ToLower(t.Title), query) && !strings.Contains(strings.ToLower(t.Note), query) {
			continue
		}
		if view == "today" {
			if p := s.project(t); p != nil && (p.Status != things.TaskStatusPending || p.InTrash) {
				continue
			}
		}
		result = append(result, t)
	}
	if view == "today" {
		slices.SortFunc(result, s.compareToday)
	} else {
		slices.SortFunc(result, compareTasks)
	}
	return result
}

func compareTasks(a, b *things.Task) int {
	if a.ScheduledDate == nil && b.ScheduledDate != nil {
		return 1
	}
	if a.ScheduledDate != nil && b.ScheduledDate == nil {
		return -1
	}
	if a.ScheduledDate != nil {
		if c := a.ScheduledDate.Compare(*b.ScheduledDate); c != 0 {
			return c
		}
	}
	return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.UUID, b.UUID))
}

func (s *State) project(t *things.Task) *things.Task {
	if len(t.ActionGroupIDs) > 0 {
		if h := s.Tasks[t.ActionGroupIDs[0]]; h != nil && len(h.ParentTaskIDs) > 0 {
			t = h
		}
	}
	if len(t.ParentTaskIDs) > 0 {
		return s.Tasks[t.ParentTaskIDs[0]]
	}
	return nil
}

type group struct {
	hasParent, areaIndex, projectIndex int
	areaID, projectID                  string
}

func (s *State) group(t *things.Task) (g group) {
	if p := s.project(t); p != nil {
		g.hasParent, g.projectIndex, g.projectID = 1, p.Index, p.UUID
		t = p
	}
	if len(t.AreaIDs) > 0 {
		g.hasParent, g.areaID = 1, t.AreaIDs[0]
		if a := s.Areas[g.areaID]; a != nil {
			g.areaIndex = a.Index
		}
	}
	return g
}

func referenceDate(t *things.Task) time.Time {
	for _, d := range []*time.Time{t.TodayIndexReferenceDate, t.ScheduledDate, t.DeadlineDate} {
		if d != nil {
			return *d
		}
	}
	return time.Time{}
}

func (s *State) compareToday(a, b *things.Task) int {
	if a.StartBucket != b.StartBucket {
		return cmp.Compare(a.StartBucket, b.StartBucket)
	}
	if s.GroupTodayByParent {
		x, y := s.group(a), s.group(b)
		if x != y {
			return cmp.Or(cmp.Compare(x.hasParent, y.hasParent), cmp.Compare(x.areaIndex, y.areaIndex),
				cmp.Compare(x.areaID, y.areaID), cmp.Compare(x.projectIndex, y.projectIndex), cmp.Compare(x.projectID, y.projectID))
		}
	}
	return cmp.Or(referenceDate(b).Compare(referenceDate(a)), cmp.Compare(a.TodayIndex, b.TodayIndex),
		cmp.Compare(a.Index, b.Index), cmp.Compare(a.UUID, b.UUID))
}
