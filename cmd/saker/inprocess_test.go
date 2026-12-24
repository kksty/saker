package main

import (
	"net/http"
	"testing"

	"github.com/kksty/saker/internal/testutil"
)

func newInProcessHost(t *testing.T, handler http.Handler) string {
	t.Helper()
	return testutil.NewServer(t, handler).URL
}
