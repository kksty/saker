package store

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

func ValidatePattern(p *model.ExperiencePattern) error {
	if p == nil {
		return nil
	}
	for _, n := range p.Nodes {
		for _, tag := range n.Tags {
			if strings.TrimSpace(tag) == "" {
				return fmt.Errorf("experience pattern has an empty tag")
			}
		}
		if n.Type != "fact" && (n.Kind != "" || n.EntityVar != "" || len(n.Tags) > 0) {
			return fmt.Errorf("fact attributes require a fact pattern node")
		}
	}
	p = model.NormalizePattern(p)
	names := map[string]string{}
	facts := 0
	for _, n := range p.Nodes {
		if n.Name == "" || names[n.Name] != "" || (n.Type != "fact" && n.Type != "intent") {
			return fmt.Errorf("invalid experience pattern node")
		}
		if n.Type != "fact" && (n.EntityVar != "" || n.Kind != "" || len(n.Tags) > 0) {
			return fmt.Errorf("fact attributes require a fact pattern node")
		}
		names[n.Name] = n.Type
		if n.Type == "fact" {
			facts++
		}
	}
	if len(names) == 0 || facts == 0 {
		return fmt.Errorf("empty experience pattern")
	}
	adj := map[string][]string{}
	seenEdges := map[string]bool{}
	for _, e := range p.Edges {
		source, target := names[e.Source], names[e.Target]
		valid := e.Kind == "premise" && source == "fact" && target == "intent" ||
			e.Kind == "produces" && source == "intent" && target == "fact"
		if !valid {
			return fmt.Errorf("invalid experience pattern edge")
		}
		key := e.Source + "\x00" + e.Target + "\x00" + e.Kind
		if seenEdges[key] {
			return fmt.Errorf("duplicate experience pattern edge")
		}
		seenEdges[key] = true
		adj[e.Source] = append(adj[e.Source], e.Target)
		adj[e.Target] = append(adj[e.Target], e.Source)
	}
	seen := map[string]bool{p.Nodes[0].Name: true}
	queue := []string{p.Nodes[0].Name}
	for i := 0; i < len(queue); i++ {
		for _, id := range adj[queue[i]] {
			if !seen[id] {
				seen[id] = true
				queue = append(queue, id)
			}
		}
	}
	if len(seen) != len(names) {
		return fmt.Errorf("experience pattern has disconnected nodes")
	}
	return nil
}

func playbookMatcherChanged(oldPattern *model.ExperiencePattern, oldRequired []string, newPattern *model.ExperiencePattern, newRequired []string) bool {
	if !reflect.DeepEqual(model.NormalizePattern(oldPattern), model.NormalizePattern(newPattern)) {
		return true
	}
	oldKeys := tagKeySet(oldRequired)
	newKeys := tagKeySet(newRequired)
	if len(oldKeys) != len(newKeys) {
		return true
	}
	for key := range oldKeys {
		if !newKeys[key] {
			return true
		}
	}
	return false
}

func tagKeySet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		if key := model.TagKey(value); key != "" {
			out[key] = true
		}
	}
	return out
}

func (s *Store) ArchivePlaybook(id string, expected time.Time, archived bool, by string) (model.Playbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, p := range s.db.Playbooks {
		if p.ID != id {
			continue
		}
		if !p.UpdatedAt.Equal(expected) {
			return model.Playbook{}, ErrPlaybookChanged
		}
		action := model.PlaybookCurateArchive
		if !archived {
			action = model.PlaybookCurateRestore
		}
		now := time.Now()
		s.db.Playbooks[i].Archived = archived
		s.db.Playbooks[i].UpdatedAt = now
		s.db.Playbooks[i].Curations = append(s.db.Playbooks[i].Curations, model.PlaybookCuration{At: now, By: by, Action: action})
		out := detachPlaybook(s.db.Playbooks[i])
		return out, s.flushNoRev("playbook")
	}
	return model.Playbook{}, os.ErrNotExist
}
