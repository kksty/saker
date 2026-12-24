package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/kksty/saker/internal/aop"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/ws"
)

type terminalControl struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

func (s *Server) nodeTerminal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.HasNode(id) {
		writeErr(w, http.StatusNotFound, "没有这个节点："+id)
		return
	}
	tn, ok := s.Exec.(executor.TerminalNode)
	if !ok {
		writeErr(w, http.StatusBadRequest, "这个实例没有 AOP 节点，也就没有宿主终端")
		return
	}
	base, token, agent, ok := tn.TerminalEndpoint(id)
	if !ok {
		writeErr(w, http.StatusBadRequest, "只有 AOP 宿主能开终端：给节点配一个 aop（本机也一样，用 cyber-harness Hub 的 scan 节点）")
		return
	}
	cols, rows := terminalSize(r)
	mode := "shell"
	if r.URL.Query().Get("mode") == "repl" {
		mode = "repl"
	}

	conn, err := ws.Upgrade(w, r)
	if err != nil {
		return
	}
	defer conn.Close()
	if id == s.LocalNode && s.LocalHostStatus != nil && !s.LocalHostStatus().Online {
		_ = conn.WriteMessage(terminalExit(s.CheckLocalHost(), true))
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()
	kind, name, repl := "shell", "", false
	if mode == "repl" {
		kind, name, repl = "repl", "main-repl", true
	}
	agent, err = aop.New(base, token).NodeID(ctx, agent)
	if err != nil {
		_ = conn.WriteMessage(terminalExit(err, true))
		return
	}
	term, err := aop.OpenTerminalKind(ctx, base, token, agent, cols, rows, kind, name, repl)
	if err != nil {
		_ = conn.WriteMessage(terminalExit(err, true))
		return
	}
	defer func() {
		if repl {
			_ = term.Detach()
			return
		}
		_ = term.Close()
	}()

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-term.Done():
				_ = conn.WriteMessage(terminalExit(terminalErr(term), false))
				cancel()
				return
			case data := <-term.Output():
				if err := conn.WriteBinary(data); err != nil {
					cancel()
					return
				}
			}
		}
	}()

	for {
		op, payload, err := conn.ReadMessageType()
		if err != nil {
			return
		}
		if op == ws.OpText {
			var ctl terminalControl
			if json.Unmarshal(payload, &ctl) == nil && ctl.Type == "resize" {
				_ = term.Resize(ctl.Cols, ctl.Rows)
			}
			continue
		}
		if err := term.Write(payload); err != nil {
			return
		}
	}
}

func terminalSize(r *http.Request) (int, int) {
	cols, _ := strconv.Atoi(r.URL.Query().Get("cols"))
	rows, _ := strconv.Atoi(r.URL.Query().Get("rows"))
	if cols <= 0 || cols > 1000 {
		cols = 100
	}
	if rows <= 0 || rows > 1000 {
		rows = 30
	}
	return cols, rows
}

func terminalErr(t *aop.Terminal) error {
	select {
	case err := <-t.Errors():
		if err != nil && err != io.EOF {
			return err
		}
	default:
	}
	return nil
}

func terminalExit(err error, fatal bool) []byte {
	body := map[string]any{"type": "exit"}
	if err != nil {
		body["message"] = err.Error()
	}
	if fatal {
		body["fatal"] = true
	}
	out, _ := json.Marshal(body)
	return out
}
