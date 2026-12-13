package api

import (
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/skills"
)

// runSkills is one dispatch's staged skill material, split by what the executor
// is being asked to do with it.
//
// The two uses were conflated: every staged path reached skillPrompt, which
// tells the model to read the whole contract before acting. That fits an
// explicit selection the operator made for this run. It does not fit the
// collaboration skill, which is optional discoverable material: staging it is
// how the model can open it from inside the case, and the collaboration section
// points at it, but a model that never collaborates should not be sent to read
// it up front (docs/05 §2).
type runSkills struct {
	// selected are case-relative files whose full contract the executor must
	// read before acting: the instance defaults plus this intent's own skills.
	selected []string
	// discoverable are case-relative files the run may open on demand. The
	// collaboration skill lands here whenever the instance has it installed.
	discoverable []string
	// discoverableSelected reports that the discoverable copy is also an
	// explicit selection this run. The collaboration section then points at the
	// explicit read requirement instead of describing it as optional reading.
	discoverableSelected bool
	// discoverableGap is why no collaboration copy was staged (not installed,
	// missing, empty). The collaboration section states the gap instead of
	// telling the model to read a file that is not there.
	discoverableGap string
}

// stageRunSkills copies this dispatch's skill material into the case and splits
// it into the two uses above. The executor's file tools resolve relative paths
// inside the session workspace; a control-plane path outside it is not readable,
// and relying on a shell to open the contract is not a contract.
//
// The collaboration copy is staged first so its case-relative name stays
// `.saker/skills/collaborate/SKILL.md` when a selected skill shares the
// directory name; when the same source is selected explicitly it is staged once
// and appears in both lists (one file, one read requirement).
func stageRunSkills(workDir, skillsDir string, selected []string) (runSkills, error) {
	var out runSkills
	var order []string
	seen := make(map[string]bool, len(selected)+1)
	add := func(abs string) {
		if abs == "" || seen[abs] {
			return
		}
		seen[abs] = true
		order = append(order, abs)
	}

	optional := ""
	if strings.TrimSpace(skillsDir) == "" {
		out.discoverableGap = "实例没有配置技能目录"
	} else if got, err := skills.Resolve([]string{skills.Collaborate}, skillsDir); err != nil {
		// The executor runs inside the case and only sees relative paths. The
		// resolver's error names the control-plane file, so it is reduced to the
		// reason the model can act on instead of leaking a host path into the
		// prompt.
		out.discoverableGap = "实例未安装或无法读取 collaborate skill"
	} else if len(got) == 1 {
		optional = got[0]
		// First, so the collaboration section's pointer is the fixed name.
		add(optional)
	}

	explicit := make(map[string]bool, len(selected))
	for _, p := range selected {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		explicit[abs] = true
		add(abs)
	}
	if len(order) == 0 {
		return out, nil
	}
	staged, err := skills.Stage(workDir, order)
	if err != nil {
		return runSkills{}, err
	}
	rel := make(map[string]string, len(order))
	for i, abs := range order {
		rel[abs] = staged[i]
	}
	if optional != "" {
		out.discoverable = append(out.discoverable, rel[optional])
		out.discoverableSelected = explicit[optional]
	}
	seenSelected := make(map[string]bool, len(selected))
	for _, p := range selected {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		if !explicit[abs] || seenSelected[abs] {
			continue
		}
		seenSelected[abs] = true
		out.selected = append(out.selected, rel[abs])
	}
	return out, nil
}
