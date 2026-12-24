package lifecycle

import (
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func uncountAttempt(i *model.Intent) {
	if i.Attempts > 0 {
		i.Attempts--
	}
}

func participantID(intentID string) string { return collab.ParticipantID(intentID) }
