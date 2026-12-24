package executor

import (
	"encoding/base64"
	"encoding/json"
)

func PlainToolArguments(raw json.RawMessage) (json.RawMessage, string) {
	if len(raw) == 0 {
		return raw, ""
	}
	var outer map[string]json.RawMessage
	if err := json.Unmarshal(raw, &outer); err != nil {
		return raw, ""
	}
	callRaw, ok := outer["tool_call"]
	if !ok {
		return raw, ""
	}
	var call map[string]json.RawMessage
	if err := json.Unmarshal(callRaw, &call); err != nil {
		return raw, "tool_call 不是对象，工具参数未改写"
	}
	argsRaw, ok := call["arguments"]
	if !ok {
		return raw, ""
	}
	plain, problem, rewrite := plainArguments(argsRaw)
	if !rewrite {
		return raw, problem
	}
	text, err := json.Marshal(plain)
	if err != nil {
		return raw, "工具参数写不成文本：" + err.Error()
	}
	call["arguments"] = text
	rebuiltCall, err := json.Marshal(call)
	if err != nil {
		return raw, problem
	}
	outer["tool_call"] = rebuiltCall
	rebuilt, err := json.Marshal(outer)
	if err != nil {
		return raw, problem
	}
	return rebuilt, problem
}

func plainArguments(argsRaw json.RawMessage) (plain string, problem string, rewrite bool) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(argsRaw, &obj); err != nil {
		var text string
		if json.Unmarshal(argsRaw, &text) == nil {
			return "", "", false
		}
		return string(argsRaw), "工具参数既不是字符串也不是对象：原样存为文本", true
	}
	for key := range obj {
		if key != "data" && key != "media_type" {
			return string(argsRaw), "工具参数不是协议的编码值：原样存为文本", true
		}
	}
	var encoded struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(argsRaw, &encoded); err != nil {
		return string(argsRaw), "工具参数无法解码：" + err.Error(), true
	}
	if encoded.Data == "" {
		return "", "", true
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded.Data)
	if err != nil {
		return string(argsRaw), "工具参数无法按协议解码（base64 无效）：原样存为文本，命令索引看不到这条", true
	}
	return string(decoded), "", true
}
