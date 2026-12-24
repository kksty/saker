package api

import (
	"testing"
	"time"

	"github.com/kksty/saker/internal/testutil"
)

const livenessWait = 30 * time.Second

func TestLivenessWaitOutlivesFixtureWindow(t *testing.T) {
	if livenessWait <= testutil.FixtureWindow {
		t.Fatalf("livenessWait=%s must exceed testutil.FixtureWindow=%s", livenessWait, testutil.FixtureWindow)
	}
}
