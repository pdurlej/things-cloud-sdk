package memory

import (
	"encoding/json"
	"fmt"
	"sort"

	things "github.com/pdurlej/things-cloud-sdk"
	"github.com/pdurlej/things-cloud-sdk/internal/cloudid"
	"github.com/pdurlej/things-cloud-sdk/internal/tasks"
)

// State is created by applying all history items in order.
// Note that the hierarchy within the state (e.g. area > tasks > tasks > check list items)
// is modelled with pointers between the different maps, so concurrent modification
// is not safe.
type State struct {
	GroupTodayByParent bool
	Areas              map[string]*things.Area
	Tasks              map[string]*things.Task
	Tags               map[string]*things.Tag
	CheckListItems     map[string]*things.CheckListItem
}

// NewState creates a new, empty state
func NewState() *State {
	return &State{
		Areas:          map[string]*things.Area{},
		Tags:           map[string]*things.Tag{},
		CheckListItems: map[string]*things.CheckListItem{},
		Tasks:          map[string]*things.Task{},
	}
}

func (s *State) updateCheckListItem(item things.CheckListActionItem) *things.CheckListItem {
	c, ok := s.CheckListItems[item.UUID()]
	if !ok {
		c = &things.CheckListItem{}
	}
	c.UUID = item.UUID()

	if item.P.CreationDate != nil {
		t := item.P.CreationDate.Time()
		c.CreationDate = *t
	}
	if item.P.ModificationDate != nil {
		c.ModificationDate = item.P.ModificationDate.Time()
	}
	if item.P.Index != nil {
		c.Index = *item.P.Index
	}
	if item.P.Title != nil {
		c.Title = *item.P.Title
	}
	if item.P.Status != nil {
		c.Status = *item.P.Status
	}
	if item.P.TaskIDs != nil {
		ids := *item.P.TaskIDs
		c.TaskIDs = cloudid.IDs(ids)
	}

	return c
}

func (s *State) updateArea(item things.AreaActionItem) *things.Area {
	a, ok := s.Areas[item.UUID()]
	if !ok {
		a = &things.Area{}
	}
	a.UUID = item.UUID()
	if item.P.IX != nil {
		a.Index = *item.P.IX
	}

	if item.P.Title != nil {
		a.Title = *item.P.Title
	}

	return a
}

func (s *State) updateTag(item things.TagActionItem) *things.Tag {
	t, ok := s.Tags[item.UUID()]
	if !ok {
		t = &things.Tag{}
	}
	t.UUID = item.UUID()

	if item.P.Title != nil {
		t.Title = *item.P.Title
	}
	if item.P.ShortHand != nil {
		t.ShortHand = *item.P.ShortHand
	}
	if item.P.ParentTagIDs != nil {
		var ids = *item.P.ParentTagIDs
		t.ParentTagIDs = cloudid.IDs(ids)
	}

	return t
}

// Update applies all items to update the aggregated state
func (s *State) Update(items ...things.Item) error {
	for _, rawItem := range items {
		id := cloudid.Canonical(rawItem.UUID)
		rawItem.UUID = id
		deleted := rawItem.Action == things.ItemActionDeleted
		if !deleted && rawItem.Action != things.ItemActionCreated && rawItem.Action != things.ItemActionModified {
			continue
		}
		switch rawItem.Kind {
		case things.ItemKindTask7, things.ItemKindTask, things.ItemKindTask5, things.ItemKindTask4, things.ItemKindTask3, things.ItemKindTask2, things.ItemKindTaskPlain:
			if deleted {
				delete(s.Tasks, id)
				continue
			}
			t, err := tasks.Apply(s.Tasks[id], rawItem)
			if err != nil {
				return fmt.Errorf("decode %s at index %d: %w", rawItem.Kind, rawItem.ServerIndex, err)
			}
			s.Tasks[id] = t
		case "Settings", "Settings2", things.ItemKindSettings, "Settings4", "Settings5":
			var prefs things.Setting
			if json.Unmarshal(rawItem.P, &prefs) == nil && prefs.GroupTodayByParent != nil {
				s.GroupTodayByParent = *prefs.GroupTodayByParent
			}
		case things.ItemKindChecklistItem, things.ItemKindChecklistItem2, things.ItemKindChecklistItem3:
			item := things.CheckListActionItem{Item: rawItem}
			if deleted {
				delete(s.CheckListItems, id)
			} else if json.Unmarshal(rawItem.P, &item.P) == nil {
				s.CheckListItems[id] = s.updateCheckListItem(item)
			}
		case things.ItemKindArea, things.ItemKindArea3, things.ItemKindAreaPlain:
			item := things.AreaActionItem{Item: rawItem}
			if deleted {
				delete(s.Areas, id)
			} else if json.Unmarshal(rawItem.P, &item.P) == nil {
				s.Areas[id] = s.updateArea(item)
			}
		case things.ItemKindTag, things.ItemKindTag4, things.ItemKindTag2, things.ItemKindTagPlain:
			item := things.TagActionItem{Item: rawItem}
			if deleted {
				delete(s.Tags, id)
			} else if json.Unmarshal(rawItem.P, &item.P) == nil {
				s.Tags[id] = s.updateTag(item)
			}
		case things.ItemKindTombstone:
			item := things.TombstoneActionItem{Item: rawItem}
			if err := json.Unmarshal(rawItem.P, &item.P); err != nil {
				return fmt.Errorf("decode tombstone at index %d: %w", rawItem.ServerIndex, err)
			}
			oid := cloudid.Canonical(item.P.DeletedObjectID)
			delete(s.Tasks, oid)
			delete(s.Areas, oid)
			delete(s.Tags, oid)
			delete(s.CheckListItems, oid)

		default:
			// Unsupported kind: skip
		}
	}
	return nil
}

// Projects returns all projects for this history
func (s *State) Projects() []*things.Task {
	tasks := []*things.Task{}
	for _, task := range s.Tasks {
		if task.Type != things.TaskTypeProject {
			continue
		}
		tasks = append(tasks, task)
	}
	return tasks
}

// Subtasks returns tasks grouped together with under a root task
func (s *State) Subtasks(root *things.Task, opts ListOption) []*things.Task {
	tasks := []*things.Task{}
	for _, task := range s.Tasks {
		if task.Status == things.TaskStatusCompleted && opts.ExcludeCompleted {
			continue
		}
		if task == root {
			continue
		}
		if task.InTrash && opts.ExcludeInTrash {
			continue
		}
		isChild := false
		for _, taskID := range task.ParentTaskIDs {
			isChild = isChild || taskID == root.UUID
		}
		if isChild {
			tasks = append(tasks, task)
		}
	}
	sort.Slice(tasks, func(i, j int) bool {
		return tasks[i].Index < tasks[j].Index
	})
	return tasks
}

func hasArea(task *things.Task, state *State) bool {
	if task == nil {
		return false
	}
	if len(task.AreaIDs) != 0 {
		return true
	}
	if len(task.ParentTaskIDs) == 0 {
		return false
	}
	for _, taskID := range task.ParentTaskIDs {
		if hasArea(state.Tasks[taskID], state) {
			return true
		}
	}
	return false
}

// TasksWithoutArea looks up top level tasks not assigned to any area, e.g. just created and placed in today
func (s *State) TasksWithoutArea() []*things.Task {
	tasks := []*things.Task{}
	for _, task := range s.Tasks {
		if task.Status == things.TaskStatusCompleted {
			continue
		}
		if len(task.ParentTaskIDs) != 0 {
			continue
		}
		if task.InTrash {
			continue
		}
		if !hasArea(task, s) {
			tasks = append(tasks, task)
		}
	}
	sort.Slice(tasks, func(i, j int) bool {
		return tasks[i].Index < tasks[j].Index
	})
	return tasks
}

// AreaByName returns an Area if the name matches
func (s *State) AreaByName(name string) *things.Area {
	for _, area := range s.Areas {
		if area.Title == name {
			return area
		}
	}
	return nil
}

// ProjectByName returns an project if the name matches
func (s *State) ProjectByName(name string) *things.Task {
	for _, task := range s.Tasks {
		if task.Type != things.TaskTypeProject {
			continue
		}
		if task.Title == name {
			return task
		}
	}
	return nil
}

// ListOption allows the result set to be filtered
type ListOption struct {
	ExcludeCompleted bool
	ExcludeInTrash   bool
}

// TasksByArea returns tasks associated with a given area
func (s *State) TasksByArea(area *things.Area, opts ListOption) []*things.Task {
	tasks := []*things.Task{}
	for _, task := range s.Tasks {
		if task.Status == things.TaskStatusCompleted && opts.ExcludeCompleted {
			continue
		}
		if task.InTrash && opts.ExcludeInTrash {
			continue
		}
		isChild := false
		for _, areaID := range task.AreaIDs {
			isChild = isChild || areaID == area.UUID
		}
		if isChild {
			tasks = append(tasks, task)
		}
	}
	sort.Slice(tasks, func(i, j int) bool {
		return tasks[i].Index < tasks[j].Index
	})
	return tasks
}

// CheckListItemsByTask returns check lists associated with a particular item
func (s *State) CheckListItemsByTask(task *things.Task, opts ListOption) []*things.CheckListItem {
	items := []*things.CheckListItem{}
	for _, item := range s.CheckListItems {
		if item.Status == things.TaskStatusCompleted && opts.ExcludeCompleted {
			continue
		}
		isChild := false
		for _, taskID := range item.TaskIDs {
			isChild = isChild || task.UUID == taskID
		}
		if isChild {
			items = append(items, item)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].Index < items[j].Index
	})
	return items
}

// Headings returns all headings within a project
func (s *State) Headings(projectID string) []*things.Task {
	tasks := []*things.Task{}
	for _, task := range s.Tasks {
		if task.Type != things.TaskTypeHeading {
			continue
		}
		for _, pid := range task.ParentTaskIDs {
			if pid == projectID {
				tasks = append(tasks, task)
				break
			}
		}
	}
	sort.Slice(tasks, func(i, j int) bool {
		return tasks[i].Index < tasks[j].Index
	})
	return tasks
}

// TasksByHeading returns tasks assigned to a specific heading (action group)
func (s *State) TasksByHeading(headingID string, opts ListOption) []*things.Task {
	tasks := []*things.Task{}
	for _, task := range s.Tasks {
		if task.Type != things.TaskTypeTask {
			continue
		}
		if task.Status == things.TaskStatusCompleted && opts.ExcludeCompleted {
			continue
		}
		if task.InTrash && opts.ExcludeInTrash {
			continue
		}
		for _, agr := range task.ActionGroupIDs {
			if agr == headingID {
				tasks = append(tasks, task)
				break
			}
		}
	}
	sort.Slice(tasks, func(i, j int) bool {
		return tasks[i].Index < tasks[j].Index
	})
	return tasks
}

// SubTags returns all child tags for a given root, ensuring sort order is kept intact
func (s *State) SubTags(root *things.Tag) []*things.Tag {
	children := []*things.Tag{}
	for _, tag := range s.Tags {
		if tag == root {
			continue
		}

		isChild := false
		for _, parentID := range tag.ParentTagIDs {
			isChild = isChild || parentID == root.UUID
		}
		if isChild {
			children = append(children, tag)
		}
	}
	sort.Slice(children, func(i, j int) bool {
		return children[i].ShortHand < children[j].ShortHand
	})
	return children
}
