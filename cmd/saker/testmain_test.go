package main

import (
	"os"
	"testing"

	"github.com/kksty/saker/internal/testutil"
)

func TestMain(m *testing.M) {
	testutil.Install()
	code := m.Run()
	testutil.Summary()
	os.Exit(code)
}
