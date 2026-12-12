package api

// The brief folds every field that has to stay on one line and bounds each list
// per row (see writeBrief), not by a section-wide byte budget. These cases pin
// the fold and the per-row bounds.

import "testing"

// U+2028 (line separator) and U+2029 (paragraph separator) are not control
// characters, so the old fold left them in place and a title or declaration
// carrying one started a new line of the brief. They have to become the same
// single space as a newline; interior spacing is still kept.
func TestSingleLineFoldsUnicodeLineSeparators(t *testing.T) {
	if got := singleLine("甲\u2028乙\u2029丙"); got != "甲 乙 丙" {
		t.Fatalf("singleLine kept a separator: %q", got)
	}
}
