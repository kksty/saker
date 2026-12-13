package report

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func BenchmarkValidateEvidence(b *testing.B) {
	// The frozen digest of the copied "sample" bytes: the validator re-hashes
	// every cited copy, so the benchmark measures that work on a valid report.
	sampleDigest := fmt.Sprintf("%x", sha256.Sum256([]byte("sample")))
	for _, n := range []int{1000, 100000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			dir := b.TempDir()
			if err := os.Mkdir(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, IndexFile), []byte("# Report"), 0o600); err != nil {
				b.Fatal(err)
			}
			db := store.DB{Evidence: make([]model.Evidence, n)}
			for i := range n {
				db.Evidence[i] = model.Evidence{ID: fmt.Sprintf("e_%06d", i), Name: "sample.txt"}
			}
			var findings []Finding
			var views []factView
			for i := n - 100; i < n; i++ {
				e := db.Evidence[i]
				rel := EvidenceDir + "/" + e.ID + "-" + e.Name
				if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte("sample"), 0o600); err != nil {
					b.Fatal(err)
				}
				f := model.Fact{ID: "f_" + e.ID, Kind: "vuln", ClaimVersion: 1, EvidenceIDs: []string{e.ID}}
				db.Facts = append(db.Facts, f)
				findings = append(findings, Finding{
					Fact: f.ID, FactClaimVersion: 1, Evidence: []string{rel},
					Title: "标题", Description: "描述", Reproduction: "复现说明",
				})
				views = append(views, factView{
					ID: f.ID, Kind: f.Kind, ClaimVersion: 1, Evidence: []string{rel},
					EvidenceDigests: map[string]string{rel: sampleDigest},
					// No judgment was recorded for this assertion; the snapshot
					// states the gap instead of leaving the field absent.
					ReviewGap: "当前断言没有核验记录（未记录）",
				})
			}
			snap, err := json.Marshal(snapshot{Facts: views})
			if err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, Snapshot), snap, 0o600); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				for _, check := range validateFindings(dir, db, findings, nil) {
					if !check.OK {
						b.Fatal(check)
					}
				}
			}
		})
	}
}
