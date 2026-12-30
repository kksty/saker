package board

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

type PromptDelta struct {
	Omitted     map[string]int      `json:"omitted,omitempty"`
	Removed     map[string][]string `json:"removed,omitempty"`
	RunningIdle map[string]int      `json:"running_idle,omitempty"`
}

type promptRow struct {
	list string
	id   string
	row  any
}

func promptRows(v View) []promptRow {
	rows := make([]promptRow, 0, len(v.Goals.Open)+len(v.Goals.NeedsReview)+len(v.Open)+len(v.Stopped)+len(v.Waiting)+len(v.Running)+len(v.Frontier))
	for _, g := range v.Goals.Open {
		rows = append(rows, promptRow{"goals.open", g.ID, g})
	}
	for _, g := range v.Goals.NeedsReview {
		rows = append(rows, promptRow{"goals.needs_review", g.ID, g})
	}
	for _, it := range v.Open {
		rows = append(rows, promptRow{"open_intents", it.ID, it})
	}
	for _, it := range v.Stopped {
		rows = append(rows, promptRow{"stopped_intents", it.ID, it})
	}
	for _, it := range v.Waiting {
		rows = append(rows, promptRow{"waiting_intents", it.ID, it})
	}
	for _, it := range v.Running {
		rows = append(rows, promptRow{"running_intents", it.ID, it})
	}
	for _, it := range v.Frontier {
		rows = append(rows, promptRow{"frontier", it.ID, it})
	}
	return rows
}

func promptRowKey(list, id string) string { return list + "\x00" + id }

func promptRowSnapshot(list string, row any) (key string, canonical string, idle int, hadIdle bool) {
	data, err := json.Marshal(row)
	if err != nil {
		return "", string(data), 0, false
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return "", string(data), 0, false
	}
	id, _ := obj["id"].(string)
	key = promptRowKey(list, id)
	if list == "running_intents" {
		if pulse, ok := obj["pulse"].(map[string]any); ok {
			if seconds, ok := pulse["idle_seconds"].(float64); ok {
				idle, hadIdle = int(seconds), true
				delete(pulse, "idle_seconds")
			}
		}
	}
	canonicalBytes, _ := json.Marshal(obj)
	return key, string(canonicalBytes), idle, hadIdle
}

func ApplyPromptDelta(v View, previous map[string]string) (View, map[string]string) {
	baseline := make(map[string]string, len(previous)+len(v.Open)+len(v.Running)+len(v.Waiting)+len(v.Frontier))
	omitted := map[string]int{}
	removed := map[string][]string{}
	runningIdle := map[string]int{}
	for _, source := range promptRows(v) {
		key, snapshot, idle, hadIdle := promptRowSnapshot(source.list, source.row)
		if key == "" {
			continue
		}
		baseline[key] = snapshot
		if old, seen := previous[key]; seen && old == snapshot {
			omitted[source.list]++
			if hadIdle {
				runID := source.id
				if it, ok := source.row.(Item); ok && it.Pulse != nil {
					runID = it.Pulse.Run
				}
				runningIdle[runID] = idle
			}
		}
	}
	doneSeen := map[string]int{}
	currentDone := make(map[string]bool, len(v.Done))
	keptDone := make([]string, 0, len(v.Done))
	for _, title := range v.Done {
		currentDone[title] = true
		occurrence := doneSeen[title]
		doneSeen[title] = occurrence + 1
		key := promptRowKey("done_intents", title+"\x00"+strconv.Itoa(occurrence))
		baseline[key] = title
		if _, seen := previous[key]; seen {
			omitted["done_intents"]++
			continue
		}
		keptDone = append(keptDone, title)
	}
	v.Done = keptDone
	for key := range previous {
		if _, still := baseline[key]; still {
			continue
		}
		list, id, ok := splitPromptRowKey(key)
		if ok {
			if list == "done_intents" {
				id, _, _ = strings.Cut(id, "\x00")
				if currentDone[id] {
					continue
				}
			}
			removed[list] = append(removed[list], id)
		}
	}
	filter := func(list string, rows []Item) []Item {
		kept := make([]Item, 0, len(rows))
		for _, row := range rows {
			key, snapshot, _, _ := promptRowSnapshot(list, row)
			if old, seen := previous[key]; seen && old == snapshot {
				continue
			}
			kept = append(kept, row)
		}
		return kept
	}
	v.Open = filter("open_intents", v.Open)
	v.Stopped = filter("stopped_intents", v.Stopped)
	v.Waiting = filter("waiting_intents", v.Waiting)
	v.Running = filter("running_intents", v.Running)
	filterGoals := func(list string, rows []GoalItem) []GoalItem {
		kept := make([]GoalItem, 0, len(rows))
		for _, row := range rows {
			key, snapshot, _, _ := promptRowSnapshot(list, row)
			if old, seen := previous[key]; seen && old == snapshot {
				continue
			}
			kept = append(kept, row)
		}
		return kept
	}
	v.Goals.Open = filterGoals("goals.open", v.Goals.Open)
	v.Goals.NeedsReview = filterGoals("goals.needs_review", v.Goals.NeedsReview)
	filterFrontier := func(rows []FrontierItem) []FrontierItem {
		kept := make([]FrontierItem, 0, len(rows))
		for _, row := range rows {
			key, snapshot, _, _ := promptRowSnapshot("frontier", row)
			if old, seen := previous[key]; seen && old == snapshot {
				continue
			}
			kept = append(kept, row)
		}
		return kept
	}
	v.Frontier = filterFrontier(v.Frontier)
	for list := range removed {
		if list == "done_intents" {
			seen := map[string]bool{}
			unique := removed[list][:0]
			for _, title := range removed[list] {
				if !seen[title] {
					seen[title] = true
					unique = append(unique, title)
				}
			}
			removed[list] = unique
		}
		sort.Strings(removed[list])
	}
	if len(omitted) > 0 || len(removed) > 0 || len(runningIdle) > 0 {
		v.PromptDelta = &PromptDelta{}
		if len(omitted) > 0 {
			v.PromptDelta.Omitted = omitted
		}
		if len(removed) > 0 {
			v.PromptDelta.Removed = removed
		}
		if len(runningIdle) > 0 {
			v.PromptDelta.RunningIdle = runningIdle
		}
	}
	return v, baseline
}

func splitPromptRowKey(key string) (string, string, bool) {
	for i := 0; i < len(key); i++ {
		if key[i] == 0 {
			return key[:i], key[i+1:], true
		}
	}
	return "", "", false
}
