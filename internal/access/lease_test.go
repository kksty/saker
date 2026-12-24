package access

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestExecutorLeaseHolderMustBeARealParticipantID(t *testing.T) {
	root := t.TempDir()
	entry, err := Create(root, Input{Name: "现场", Kind: "browser", Origin: "https://example.test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range []string{"pt_", "worker", "commander"} {
		holder := BrowserLease{Owner: owner, RunID: "r_x", IntentID: "in_x", Generation: 1}
		if _, err := AcquireBrowser(root, entry.ID, holder); !errors.Is(err, ErrLeaseIdentity) {
			t.Fatalf("owner %q with a run id was accepted: %v", owner, err)
		}
	}
}

func TestBrowserLeasePersistsAndRejectsOtherOwnersAndStaleReturns(t *testing.T) {
	root := t.TempDir()
	entry, err := Create(root, Input{Name: "共享现场", Kind: "browser", Origin: "https://example.test"})
	if err != nil {
		t.Fatal(err)
	}
	owner := BrowserLease{Owner: "pt_a", RunID: "r_a", IntentID: "in_a", Generation: 1}
	first, err := AcquireBrowser(root, entry.ID, owner)
	if err != nil {
		t.Fatal(err)
	}
	again, err := AcquireBrowser(root, entry.ID, owner)
	if err != nil || again.ID != first.ID {
		t.Fatalf("retry changed ownership: %+v %v", again, err)
	}
	other := BrowserLease{Owner: "pt_b", RunID: "r_b", IntentID: "in_b", Generation: 1}
	if _, err := AcquireBrowser(root, entry.ID, other); err == nil {
		t.Fatal("another worker took the occupied browser")
	}
	read, err := Get(root, entry.ID)
	if err != nil || read.Lease == nil || read.Lease.ID != first.ID {
		t.Fatalf("reopened ownership = %+v %v", read, err)
	}
	if err := Delete(root, entry.ID); err == nil {
		t.Fatal("deleted occupied browser")
	}
	if err := ReleaseBrowser(root, entry.ID, first.ID, other); err == nil {
		t.Fatal("another worker returned the owner lease")
	}
	if err := ReleaseBrowser(root, entry.ID, first.ID, owner); err != nil {
		t.Fatal(err)
	}
	second, err := AcquireBrowser(root, entry.ID, other)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == first.ID {
		t.Fatal("acquisition identity was reused")
	}
	if err := ReleaseBrowser(root, entry.ID, first.ID, owner); err == nil {
		t.Fatal("old return released a new holder")
	}
}

func TestDamagedLeaseCannotBeTreatedAsAnIdleBrowser(t *testing.T) {
	root := t.TempDir()
	entry, err := Create(root, Input{Name: "现场", Kind: "browser", Origin: "https://example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".access", entry.ID, "lease.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Get(root, entry.ID); err == nil {
		t.Fatal("invalid lease read as idle")
	}
	if _, err := AcquireBrowser(root, entry.ID, BrowserLease{Owner: "operator"}); err == nil {
		t.Fatal("invalid lease overwritten")
	}
}

func TestLeaseFenceIsHolderIdentityNotAttemptGeneration(t *testing.T) {
	root := t.TempDir()
	entry, err := Create(root, Input{Name: "现场", Kind: "browser", Origin: "https://example.test"})
	if err != nil {
		t.Fatal(err)
	}
	holder := BrowserLease{Owner: "pt_a", RunID: "r_a", IntentID: "in_a", Generation: 5}
	lease, err := AcquireBrowser(root, entry.ID, holder)
	if err != nil {
		t.Fatal(err)
	}
	reverted := holder
	reverted.Generation = 3
	if err := ReleaseBrowser(root, entry.ID, lease.ID, reverted); err != nil {
		t.Fatalf("same holder could not release after the attempt counter moved: %v", err)
	}
	next := BrowserLease{Owner: "pt_b", RunID: "r_b", IntentID: "in_b", Generation: 3}
	second, err := AcquireBrowser(root, entry.ID, next)
	if err != nil {
		t.Fatal(err)
	}
	oldRunSameIntent := holder
	oldRunSameIntent.RunID = "r_a2"
	if err := ReleaseBrowser(root, entry.ID, second.ID, oldRunSameIntent); err == nil {
		t.Fatal("a run of the same intent released another run's lease")
	}
	if err := ReleaseBrowser(root, entry.ID, second.ID, next); err != nil {
		t.Fatal(err)
	}
}

func TestLeaseRefusesHalfAnOwnerIdentity(t *testing.T) {
	root := t.TempDir()
	entry, err := Create(root, Input{Name: "现场", Kind: "browser", Origin: "https://example.test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, holder := range []BrowserLease{
		{Owner: "pt_a", RunID: "r_a"},
		{Owner: "pt_a", IntentID: "in_a"},
		{Owner: "operator", RunID: "r_a", IntentID: "in_a"},
		{Owner: "not-a-participant", RunID: "r_a", IntentID: "in_a"},
	} {
		if _, err := AcquireBrowser(root, entry.ID, holder); err == nil {
			t.Fatalf("half/incorrect owner identity was accepted: %+v", holder)
		}
	}
	if read, err := Get(root, entry.ID); err != nil || read.Lease != nil {
		t.Fatalf("a refused acquisition still wrote a lease: %+v %v", read.Lease, err)
	}
}
