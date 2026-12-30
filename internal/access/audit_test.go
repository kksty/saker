package access

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAccessAuditIsAppendOnlyPrivateAndContainsNoHeaders(t *testing.T) {
	root := t.TempDir()
	path := AuditPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}
	first := AuditRecord{
		Event: "use_issued", UseID: "au_1", AccessID: "ac_1", MaterialSHA256: "digest",
		ParticipantID: "pt_in_1", RunID: "r_1", IntentID: "in_1", Generation: 1,
		TargetOrigin: "https://example.test", TargetPath: "/api/orders", Sharing: SharingProject,
		Purpose: "核对订单",
	}
	second := AuditRecord{Event: "use_denied", UseID: "au_2", AccessID: "ac_1", Reason: "目标路径不在凭据允许的 path_prefixes 内"}
	if err := AppendAudit(root, first); err != nil {
		t.Fatal(err)
	}
	if err := AppendAudit(root, second); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("audit mode = %o, want 600", info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(strings.Split(strings.TrimSpace(string(raw)), "\n")) != 2 {
		t.Fatalf("append-only audit should keep two records: %s", raw)
	}
	rows, err := ReadAudit(root)
	if err != nil || len(rows) != 2 {
		t.Fatalf("audit rows = %+v, err=%v", rows, err)
	}
	if rows[0].Event != "use_issued" || rows[0].UseID != "au_1" || rows[0].ParticipantID != "pt_in_1" || rows[0].TargetPath != "/api/orders" {
		t.Fatalf("first audit row changed: %+v", rows[0])
	}
	if rows[1].Event != "use_denied" || rows[1].Reason == "" {
		t.Fatalf("second audit row changed: %+v", rows[1])
	}
}
