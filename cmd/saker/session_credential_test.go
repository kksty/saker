package main

import (
	"testing"

	"github.com/kksty/saker/internal/collab"
)

func sessionCredential(t *testing.T, registry *collab.Registry, project string) collab.Identity {
	t.Helper()
	ident, err := registry.Issue(collab.Identity{
		ProjectID: project, ParticipantID: collab.CommanderID, RunID: "r_session",
	})
	if err != nil {
		t.Fatal(err)
	}
	return ident
}
