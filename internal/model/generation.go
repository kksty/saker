package model

func DispatchGeneration(in Intent, runs []Run) int {
	generation := in.Attempts
	for _, run := range runs {
		if run.IntentID == in.ID && run.Generation > generation {
			generation = run.Generation
		}
	}
	return generation
}

func DispatchGenerations(intents []Intent, runs []Run) map[string]int {
	out := make(map[string]int, len(intents))
	for _, in := range intents {
		out[in.ID] = in.Attempts
	}
	for _, run := range runs {
		if run.Generation > out[run.IntentID] {
			out[run.IntentID] = run.Generation
		}
	}
	return out
}
