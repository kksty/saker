package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func writeSayMarker(t *testing.T, workDir string) {
	t.Helper()
	path := filepath.Join(workDir, ".saker")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "aop-session.json"),
		[]byte(`{"url":"http://host:18766","agent":"local","session":"sess-1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if runID, _, ok := aopexec.ReadSessionBinding(workDir); ok && strings.TrimSpace(runID) != "" {
		if err := aopexec.BindSession(workDir, runID, "sess-1"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSayIntentDeliversIntoLiveRun(t *testing.T) {
	s, _, in := newSteerServer(t)
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	posts := installPostRecorder(s)

	id, err := s.SayIntent(context.Background(), in.ID, "收窄到登录口", "", true)
	if err != nil {
		t.Fatal(err)
	}
	post := posts.last()
	if post.ToParticipantID != collab.ParticipantID(in.ID) || post.From != collab.OperatorID ||
		post.Kind != "say" || !post.Interrupt || !strings.Contains(post.Text, "收窄到登录口") {
		t.Fatalf("IOA say = %+v", post)
	}
	if post.EventID != id {
		t.Fatalf("say id = %q, IOA application id = %q", id, post.EventID)
	}
	if _, ok := s.Store.MessageByID(id); ok {
		t.Fatalf("say message %q was written to the ledger", id)
	}
	after, _ := s.Store.GetIntent(in.ID)
	if after.SayCount != 1 || len(after.Interjections) != 0 {
		t.Fatalf("say_count=%d interjections=%+v", after.SayCount, after.Interjections)
	}
	s.CancelAll()
	if !s.WaitIdle(2 * time.Second) {
		t.Fatal("run did not stop")
	}
}

func TestSayIntentHasNoHardCapAndMissingSession(t *testing.T) {
	s, _, in := newSteerServer(t)
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	installPostRecorder(s)
	for i := 0; i < 6; i++ {
		if _, err := s.SayIntent(context.Background(), in.ID, "补充信息", "", false); err != nil {
			t.Fatalf("say %d: %v", i, err)
		}
	}
	if after, _ := s.Store.GetIntent(in.ID); after.SayCount != 6 {
		t.Fatalf("say_count = %d, want 6", after.SayCount)
	}

	pending, err := s.Store.CreateIntent(model.Intent{Title: "没有会话", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SayIntent(context.Background(), pending.ID, "x", "", false); !errors.Is(err, ErrSayNotRunning) {
		t.Fatalf("pending say = %v, want ErrSayNotRunning", err)
	}
	s.CancelAll()
	if !s.WaitIdle(2 * time.Second) {
		t.Fatal("run did not stop")
	}
}
