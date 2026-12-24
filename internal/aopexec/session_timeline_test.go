package aopexec

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/kksty/saker/internal/aop"
	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/executor"
)

type timelinePage struct {
	events     int
	nextCursor string
	errStatus  int
}

func fakeTimelineHub(t *testing.T, answer func(page int, afterCursor string) timelinePage) (*httptest.Server, *int32) {
	t.Helper()
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cyber.rpc.chat.SessionService/ListEvents" {
			http.NotFound(w, r)
			return
		}
		var request pb.ListEventsRequest
		if !readProtojsonBody(r, &request) {
			http.Error(w, `{"code":"invalid_argument","message":"bad request"}`, http.StatusBadRequest)
			return
		}
		page := int(atomic.AddInt32(&calls, 1) - 1)
		answerPage := answer(page, request.GetAfterCursor())
		if answerPage.errStatus != 0 {
			http.Error(w, `{"code":"unavailable","message":"timeline is not readable"}`, answerPage.errStatus)
			return
		}
		response := &pb.ListEventsResponse{NextCursor: answerPage.nextCursor}
		for i := 0; i < answerPage.events; i++ {
			response.Events = append(response.Events, &pb.EventDelivery{
				Cursor: request.GetAfterCursor() + "/" + itoa(page) + "/" + itoa(i),
				Event: &pb.Event{SessionId: request.GetSessionId(), Payload: &pb.Event_TurnStarted{
					TurnStarted: &pb.TurnStarted{},
				}},
			})
		}
		body, marshalErr := protojson.Marshal(response)
		if marshalErr != nil {
			t.Errorf("encode timeline response: %v", marshalErr)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	return server, &calls
}

func TestTimelineReadReachingThePageBoundIsNotComplete(t *testing.T) {
	server, calls := fakeTimelineHub(t, func(page int, afterCursor string) timelinePage {
		return timelinePage{events: 1, nextCursor: "cursor-" + itoa(page+1)}
	})
	client := aop.New(server.URL, "tok")

	events, err := pageSessionTimeline(context.Background(), client, "s-old")
	if err == nil {
		t.Fatalf("pageSessionTimeline returned %d events with no error; a page-bound read is not the whole timeline", len(events))
	}
	if events != nil {
		t.Fatalf("events = %d, want nil: partial pages must not be presented as the timeline", len(events))
	}
	var incomplete *timelineIncomplete
	if !errors.As(err, &incomplete) {
		t.Fatalf("error = %v (%T), want timelineIncomplete", err, err)
	}
	if got := int(atomic.LoadInt32(calls)); got != sessionTimelineMaxPages {
		t.Fatalf("ListEvents calls = %d, want the page bound %d", got, sessionTimelineMaxPages)
	}
	if !strings.Contains(err.Error(), "页") || strings.Contains(err.Error(), "20000") {
		t.Fatalf("error = %v, want the page bound as the reason, not an event count", err)
	}
}

func TestTimelineReadConfirmsTheLastPage(t *testing.T) {
	server, _ := fakeTimelineHub(t, func(page int, afterCursor string) timelinePage {
		switch page {
		case 0:
			return timelinePage{events: 1, nextCursor: "cursor-1"}
		default:
			return timelinePage{events: 1}
		}
	})
	client := aop.New(server.URL, "tok")
	events, err := pageSessionTimeline(context.Background(), client, "s-old")
	if err != nil {
		t.Fatalf("pageSessionTimeline: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
}

func TestTimelineReadEmptyIsComplete(t *testing.T) {
	server, _ := fakeTimelineHub(t, func(page int, afterCursor string) timelinePage {
		return timelinePage{}
	})
	client := aop.New(server.URL, "tok")
	events, err := pageSessionTimeline(context.Background(), client, "s-old")
	if err != nil {
		t.Fatalf("empty complete timeline: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("events = %d, want 0", len(events))
	}
}

func TestTimelineReadFailureIsNotAnEmptyTimeline(t *testing.T) {
	server, _ := fakeTimelineHub(t, func(page int, afterCursor string) timelinePage {
		return timelinePage{errStatus: http.StatusInternalServerError}
	})
	client := aop.New(server.URL, "tok")
	_, err := sessionTimeline(context.Background(), client, "s-old")
	if err == nil {
		t.Fatal("sessionTimeline returned no error for an unreadable timeline")
	}
	if !strings.Contains(err.Error(), "读取旧会话事件失败") {
		t.Fatalf("error = %v, want it to name the read failure", err)
	}
}

func TestTimelineCursorThatDoesNotAdvanceIsNotComplete(t *testing.T) {
	server, _ := fakeTimelineHub(t, func(page int, afterCursor string) timelinePage {
		if afterCursor == "" {
			return timelinePage{events: 1, nextCursor: "cursor-1"}
		}
		return timelinePage{events: 1, nextCursor: afterCursor}
	})
	client := aop.New(server.URL, "tok")
	events, err := pageSessionTimeline(context.Background(), client, "s-old")
	if err == nil {
		t.Fatalf("pageSessionTimeline returned %d events with no error for a stalled cursor", len(events))
	}
	if events != nil {
		t.Fatalf("events = %d, want nil for a stalled cursor", len(events))
	}
	if !strings.Contains(err.Error(), "游标未推进") {
		t.Fatalf("error = %v, want it to name the stalled cursor", err)
	}
}

func TestHistoryRebuildLeavesTheHistoryFileUntouchedWhenTheReadIsIncomplete(t *testing.T) {
	server, _ := fakeTimelineHub(t, func(page int, afterCursor string) timelinePage {
		return timelinePage{events: 1, nextCursor: "cursor-" + itoa(page+1)}
	})
	work := t.TempDir()
	path := filepath.Join(work, filepath.FromSlash(historyFileRel))
	known := []byte(`{"keep":"this is the last readable history"}` + "\n")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, known, 0o600); err != nil {
		t.Fatal(err)
	}
	ex := &Executor{BaseURL: server.URL, Token: "tok"}
	_, err := ex.rebuildFromHistory(context.Background(), nil, executor.Request{WorkDir: work}, "s-old")
	if err == nil {
		t.Fatal("rebuildFromHistory accepted a partial timeline")
	}
	if !strings.Contains(err.Error(), "未能确认已读完") {
		t.Fatalf("error = %v, want the incomplete timeline reason", err)
	}
	after, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatalf("history file: %v", readErr)
	}
	if string(after) != string(known) {
		t.Fatalf("history file rewritten with a partial read:\n%s", after)
	}
}

func TestHistoryRebuildNamesAnEmptyTimeline(t *testing.T) {
	server, _ := fakeTimelineHub(t, func(page int, afterCursor string) timelinePage {
		return timelinePage{}
	})
	ex := &Executor{BaseURL: server.URL, Token: "tok"}
	_, err := ex.rebuildFromHistory(context.Background(), nil, executor.Request{WorkDir: t.TempDir()}, "s-old")
	if err == nil || !strings.Contains(err.Error(), "没有可恢复的事件") {
		t.Fatalf("rebuildFromHistory error = %v, want it to name the empty timeline", err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}

func readProtojsonBody(r *http.Request, out proto.Message) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || len(raw) == 0 {
		return false
	}
	return protojson.Unmarshal(raw, out) == nil
}
