package api

import (
	"fmt"

	"github.com/kksty/saker/internal/model"
)

// Playbook read projections keep the native read tool from pulling bodies and
// append-only history that it never shows. The default (empty/full) response is
// unchanged for the Web console and other clients.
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

// projectPlaybook narrows the wire shape for the three model-facing reads:
//
//   - index: the list and recall rows. Identity, status, applicability, tags,
//     result and the derived source/content flags stay; the body, structured
//     pattern, confirmation/curation history and provenance/change detail go.
//   - read: one entry read by id. The body and its provenance/change reasons
//     stay; structured pattern and append-only confirmation/curation history go.
//
// SourceChanged/ContentChanged are the row's derived flags; their reasons are
// only in the read projection. Callers validate the parameter before use.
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
