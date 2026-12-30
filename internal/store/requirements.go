package store

import "github.com/kksty/saker/internal/model"

func cleanRequirements(values []string) []string {
	return model.NormalizeTags(values, 0)
}
