package store

import (
	"runtime/debug"

	"github.com/kksty/saker/internal/model"
)

var controllerRevision, controllerBuildState = func() (revision, state string) {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, kv := range info.Settings {
			switch kv.Key {
			case "vcs.revision":
				revision = kv.Value
			case "vcs.modified":
				switch kv.Value {
				case "true":
					state = "dirty"
				case "false":
					state = "clean"
				}
			}
		}
	}
	return
}()

func stampRunIdentity(r *model.Run) {
	r.ControllerRevision, r.ControllerBuildState = controllerRevision, controllerBuildState
	r.SessionModel = ""
}
