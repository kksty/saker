package api

// The brief folds every field that has to stay on one line and bounds each list
// per row (see writeBrief), not by a section-wide byte budget. These cases pin
// the fold and the per-row bounds.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// U+2028 (line separator) and U+2029 (paragraph separator) are not control
// characters, so the old fold left them in place and a title or declaration
// carrying one started a new line of the brief. They have to become the same
// single space as a newline; interior spacing is still kept.
func TestSingleLineFoldsUnicodeLineSeparators(t *testing.T) {
	if got := singleLine("甲\u2028乙\u2029丙"); got != "甲 乙 丙" {
		t.Fatalf("singleLine kept a separator: %q", got)
	}
}

// The parked list is bounded by maxBriefItems, not by a byte budget. Before the
// fix a 160-rune park reason (up to ~480 bytes) spent the whole 1000-byte
// section after two rows, so the remaining lists were cut to one or two rows and
// a list of exactly maxBriefItems rows still wrote the "truncated" tail.
func TestBriefParkedListIsCountBounded(t *testing.T) {
	db := store.DB{Intents: []model.Intent{{ID: "in_a", Title: "本轮"}}}
	for i := 1; i <= maxBriefItems; i++ {
		db.Intents = append(db.Intents, model.Intent{
			ID: fmt.Sprintf("in_p%d", i), Title: fmt.Sprintf("停%d", i),
			Status: model.StatusParked, ParkReason: strings.Repeat("理", parkReasonRunes),
		})
	}
	prompt := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for i := 1; i <= maxBriefItems; i++ {
		if !strings.Contains(prompt, fmt.Sprintf("- 停%d：", i)) {
			t.Fatalf("parked row %d is missing with long reasons:\n%s", i, prompt)
		}
	}
	if strings.Contains(prompt, "清单已截断") {
		t.Fatalf("eight parked rows triggered the truncation tail:\n%s", prompt)
	}

	// The ninth row is what the count bound cuts; the tail points at the source.
	db.Intents = append(db.Intents, model.Intent{
		ID: "in_p9", Title: "停9", Status: model.StatusParked, ParkReason: "理由",
	})
	prompt = BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(prompt, "清单已截断") {
		t.Fatalf("the ninth parked row did not reach the count bound:\n%s", prompt)
	}
	if strings.Contains(prompt, "- 停9：") {
		t.Fatalf("the ninth parked row was printed past the bound:\n%s", prompt)
	}
}

// Same bound for the running list: eight rows is a complete list, so it carries
// no tail. The old byte budget let the other two lists' text shorten this one.
func TestBriefRunningListIsCountBounded(t *testing.T) {
	db := store.DB{Intents: []model.Intent{{ID: "in_a", Title: "本轮"}}}
	for i := 1; i <= maxBriefItems; i++ {
		db.Intents = append(db.Intents, model.Intent{
			ID: fmt.Sprintf("in_r%d", i), Title: fmt.Sprintf("跑%d", i), Status: model.StatusRunning,
		})
	}
	prompt := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for i := 1; i <= maxBriefItems; i++ {
		if !strings.Contains(prompt, fmt.Sprintf("- 跑%d\n", i)) {
			t.Fatalf("running row %d is missing:\n%s", i, prompt)
		}
	}
	if strings.Contains(prompt, "其余在跑意图见") {
		t.Fatalf("eight running rows triggered the truncation tail:\n%s", prompt)
	}

	db.Intents = append(db.Intents, model.Intent{
		ID: "in_r9", Title: "跑9", Status: model.StatusRunning,
	})
	prompt = BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(prompt, "其余在跑意图见") {
		t.Fatalf("the ninth running row did not reach the count bound:\n%s", prompt)
	}
	if !strings.Contains(prompt, "- 跑8\n") || strings.Contains(prompt, "- 跑9") {
		t.Fatalf("the cut is not the ninth row:\n%s", prompt)
	}
}

// A title is one field of one row. Before the fix the raw title was written, so
// a newline in it started a line the reader could not tell from the list's own.
func TestBriefTitlesCannotForgeAListRow(t *testing.T) {
	db := store.DB{Intents: []model.Intent{
		{ID: "in_a", Title: "本轮"},
		{ID: "in_b", Title: "乙\n伪造行", Status: model.StatusRunning},
	}}
	prompt := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if strings.Contains(prompt, "\n伪造行") {
		t.Fatalf("a newline title forged a list row:\n%s", prompt)
	}
	if !strings.Contains(prompt, "- 乙 伪造行\n") {
		t.Fatalf("the title did not render inline:\n%s", prompt)
	}
}

// Without a section budget each row needs its own ceiling: the title is folded
// to one line and clipped at briefTitleRunes, so a '#' inside it cannot start a
// line and a long title cannot push the rest of the brief out of view.
func TestBriefTitlesAreClippedToOneLine(t *testing.T) {
	title := "# 伪造\n" + strings.Repeat("长", 100)
	db := store.DB{Intents: []model.Intent{
		{ID: "in_a", Title: "本轮"},
		{ID: "in_b", Title: title, Status: model.StatusRunning},
	}}
	prompt := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if strings.Contains(prompt, "\n# 伪造") {
		t.Fatalf("a '#'-leading title started a line of its own:\n%s", prompt)
	}
	const header = "在跑的其他意图"
	at := strings.Index(prompt, header)
	if at < 0 {
		t.Fatalf("the running list is missing:\n%s", prompt)
	}
	rest := prompt[at:]
	lineStart := strings.Index(rest, "\n- ")
	if lineStart < 0 {
		t.Fatalf("the peer row is missing:\n%s", prompt)
	}
	rest = rest[lineStart+len("\n- "):]
	end := strings.Index(rest, "\n")
	if end < 0 {
		end = len(rest)
	}
	shown := rest[:end]
	if !strings.HasSuffix(shown, "…") || len([]rune(shown)) != briefTitleRunes+1 {
		t.Fatalf("title was not folded and clipped to %d runes: %q", briefTitleRunes, shown)
	}
}

// The other two lists draw titles the same way: a newline must not survive, and
// the labels around the title stay as written.
func TestBriefParkedAndFailedTitlesAreFolded(t *testing.T) {
	db := store.DB{Intents: []model.Intent{
		{ID: "in_a", Title: "本轮"},
		{ID: "in_parked", Title: "停\n放", Status: model.StatusParked},
		{ID: "in_failed", Title: "失\n败", Status: model.StatusPending, StoppedReason: "运行失败：x"},
	}}
	prompt := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if strings.Contains(prompt, "停\n放") || strings.Contains(prompt, "失\n败") {
		t.Fatalf("a parked/failed title kept its newline:\n%s", prompt)
	}
	for _, want := range []string{"- 停 放：没有记录理由", "- 失 败：没有记录原因"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("brief missing %q:\n%s", want, prompt)
		}
	}
}
