package aopexec

import "errors"

func AdoptSessionForResume(workDir, sessionID string) error {
	if sessionID == "" {
		return errors.New("替换 session 的 id 为空")
	}
	m, ok := readMarker(workDir)
	if !ok {
		return errors.New("案例没有 AOP 会话标记，无法接管替换会话")
	}
	m.Session = sessionID
	m.Turn = ""
	m.Cursor = ""
	return writeMarker(workDir, m)
}
