//go:build !windows

package host

import (
	"testing"
)

func TestChildEnvPathFixupOnPOSIX(t *testing.T) {
	want := "/usr/local/bin:/usr/bin:/bin"
	t.Setenv("PATH", want)
	h := &Host{cfg: Config{Logf: func(string, ...any) {}}}
	if got := envValue(h.childEnv(nil), "PATH"); got != want {
		t.Fatalf("PATH = %q, want it unchanged %q", got, want)
	}
}
