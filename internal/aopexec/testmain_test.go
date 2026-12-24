package aopexec

import (
	"os"
	"testing"

	"github.com/kksty/saker/internal/testutil"
	"github.com/kksty/saker/internal/ws"
)

func TestMain(m *testing.M) {
	restore := ws.SetNetDialForTests(testutil.RetryDial(nil))
	code := m.Run()
	restore()
	testutil.Summary()
	os.Exit(code)
}
