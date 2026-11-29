package main

// `saker declare` is the write half of the session CLI: the structured
// declaration entry (docs/02 step 3) takes one JSON observation plus the
// invocation identity the harness exported to the tool subprocess. Keeping the
// merge here instead of in the prompt means the model writes only the
// observation and cannot forget — or forge — session/turn/call.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// cliDeclareMaxBytes mirrors the endpoint's request cap so an oversized body
// fails at the caller with a readable message instead of a truncated JSON.
const cliDeclareMaxBytes = 1 << 20

func cliDeclare(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	fs, cfg := newCLIFlags("declare")
	fs.Lookup("base").Usage = "参与者 API 基址（默认 $SAKER_AGENT；也可给 SAKER_API + SAKER_PROJECT）"
	inline := fs.String("json", "", "声明 JSON（单条）；省略时从 stdin 读取")
	if ok, code := cliParse(fs, args, stdout, stderr); !ok {
		return code
	}
	var raw []byte
	if strings.TrimSpace(*inline) != "" {
		raw = []byte(*inline)
	} else {
		var err error
		raw, err = io.ReadAll(io.LimitReader(stdin, cliDeclareMaxBytes+1))
		if err != nil {
			return cliFail(stderr, fmt.Errorf("读取声明失败：%v", err))
		}
		if len(raw) > cliDeclareMaxBytes {
			return cliInvalid(stderr, "声明超过 1 MiB")
		}
	}
	body, err := cliDeclarationBody(raw, getenv)
	if err != nil {
		return cliInvalid(stderr, err.Error())
	}
	conn, err := cfg.resolveAgent(getenv)
	if err != nil {
		return cliConfigFail(stderr, err)
	}
	resp, err := conn.post("/declarations", body)
	if err != nil {
		return cliFail(stderr, err)
	}
	fmt.Fprintln(stdout, strings.TrimSpace(string(resp)))
	return 0
}

// cliDeclarationBody merges the harness invocation identity into one
// declaration object. The identity is platform-owned: a body that carries its
// own session_id/turn_id/call_id is overwritten, never trusted.
func cliDeclarationBody(raw []byte, getenv func(string) string) ([]byte, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimSpace(raw), &obj); err != nil {
		return nil, fmt.Errorf("声明必须是一个 JSON 对象：%v", err)
	}
	if obj == nil {
		return nil, fmt.Errorf("声明必须是一个 JSON 对象")
	}
	session := strings.TrimSpace(getenv("CYBER_INVOCATION_SESSION"))
	turn := strings.TrimSpace(getenv("CYBER_INVOCATION_TURN"))
	call := strings.TrimSpace(getenv("CYBER_INVOCATION_CALL"))
	if session == "" || turn == "" || call == "" {
		return nil, fmt.Errorf("缺少工具调用身份：CYBER_INVOCATION_SESSION/TURN/CALL 由 harness 在 bash 工具子进程里注入，不要自己填")
	}
	for key, value := range map[string]string{"session_id": session, "turn_id": turn, "call_id": call} {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("编码调用身份失败：%v", err)
		}
		obj[key] = encoded
	}
	return json.Marshal(obj)
}

// post performs one authenticated JSON write. The body of a non-2xx answer is
// clipped and returned as cliAPIError, the same shape the read verbs report.
func (c cliConn) post(path string, body []byte) ([]byte, error) {
	req, err := http.NewRequest(http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("请求地址无效：%v", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连不上控制面：%v", err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败：%v", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &cliAPIError{status: resp.StatusCode, body: cliClipRunes(cliClean(string(out)), 300)}
	}
	return out, nil
}
