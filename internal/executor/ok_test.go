package executor

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOKBitSurvivesMarshallingWhenFalse(t *testing.T) {
	failed := Event{Kind: KindToolResult, Tool: "bash"}
	failed.OK = BoolPtr(false)
	line, err := json.Marshal(failed)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(line), `"ok":false`) {
		t.Fatalf("a failed tool_result lost its ok bit: %s", line)
	}

	text := Event{Kind: KindMessage, Role: "assistant", Text: "hi"}
	line, err = json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(line), `"ok"`) {
		t.Fatalf("a text event grew an outcome bit: %s", line)
	}

	var absent Event
	if err := json.Unmarshal([]byte(`{"kind":"tool_result","tool":"bash"}`), &absent); err != nil {
		t.Fatal(err)
	}
	if absent.IsOK() || absent.NotOK() {
		t.Fatalf("row without the bit = IsOK %v NotOK %v, want neither", absent.IsOK(), absent.NotOK())
	}

	ok := Event{Kind: KindToolResult, Tool: "bash"}
	ok.OK = BoolPtr(true)
	if !ok.IsOK() || ok.NotOK() {
		t.Fatalf("recorded success = IsOK %v NotOK %v, want IsOK", ok.IsOK(), ok.NotOK())
	}
}
