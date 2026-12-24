package api

import "strings"

func withBoardAnchor(prompt string) string {
	if strings.Contains(prompt, promptBoardAnchor) {
		return prompt
	}
	return prompt + "\n" + promptBoardAnchor + "{}\n"
}
