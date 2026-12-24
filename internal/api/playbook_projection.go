package api

import (
	"fmt"

	"github.com/kksty/saker/internal/model"
)

const (
	playbookProjectionFull  = "full"
	playbookProjectionIndex = "index"
	playbookProjectionRead  = "read"
)

func validatePlaybookProjection(projection string) error {
	switch projection {
	case "", playbookProjectionFull, playbookProjectionIndex, playbookProjectionRead:
		return nil
	default:
		return fmt.Errorf("invalid playbook projection")
	}
}

func projectPlaybook(projection string, p model.Playbook) model.Playbook {
	switch projection {
	case playbookProjectionIndex:
		p.Doc = ""
		p.Pattern = nil
		p.Confirmations = nil
		p.Curations = nil
		p.SourceRunID = ""
		p.FromFactIDs = nil
		p.FromFactVersions = nil
		p.FromFactClaims = nil
		p.SourceChange = ""
		p.ContentChange = ""
	case playbookProjectionRead:
		p.Pattern = nil
		p.Confirmations = nil
		p.Curations = nil
		p.FromFactVersions = nil
	}
	return p
}
