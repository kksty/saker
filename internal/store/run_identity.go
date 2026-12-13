package store

import (
	"runtime/debug"

	"github.com/kksty/saker/internal/model"
)

// Read the running process once. A newer executable on disk cannot date a run.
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
	// ConfiguredModel is only what the caller configured. Model is the
	// compatibility display field and can hold a node-declared name (the node
	// registry is not a saved model configuration), so deriving configured
	// provenance from it would label an unconfigured run as configured.
	r.SessionModel = ""
}
