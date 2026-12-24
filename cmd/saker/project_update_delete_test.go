package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDeleteWaitsForInFlightSettingsUpdate(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{NoDecider: true})
	p, err := mgr.Create("busy", "acme.example")
	if err != nil {
		t.Fatal(err)
	}

	release := p.LockLifecycle()
	done := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodDelete, "/api/projects/"+p.ID+"?confirm="+p.ID, nil)
		h.deleteProject(rec, r, p.ID)
		done <- rec.Code
	}()

	select {
	case code := <-done:
		release()
		t.Fatalf("delete finished with %d while a settings update held the project: the two operations are not serialised", code)
	case <-time.After(200 * time.Millisecond):
	}
	release()

	select {
	case code := <-done:
		if code != http.StatusOK {
			t.Fatalf("delete after the update released the project = %d, want 200", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("delete did not finish after the settings update released the project")
	}
	if mgr.Get(p.ID) != nil {
		t.Fatal("project survived the delete")
	}
	if _, err := os.Stat(p.Dir); !os.IsNotExist(err) {
		t.Fatalf("deleted project directory still exists: %v", err)
	}
}

func TestConcurrentSettingsUpdateAndDeleteNeverPanic(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{NoDecider: true})
	const rounds = 20
	for i := 0; i < rounds; i++ {
		p, err := mgr.Create("race", "acme.example")
		if err != nil {
			t.Fatal(err)
		}
		if k := h.attach(p); k == nil {
			t.Fatalf("round %d: create attached no runtime", i)
		}
		var (
			wg       sync.WaitGroup
			putCode  int
			delCode  int
			putBody  string
			delBody  string
			panicked = make(chan any, 2)
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					panicked <- r
				}
			}()
			rec := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPut, "/api/projects/"+p.ID, strings.NewReader(`{"reviews_disabled":false}`))
			h.updateProject(rec, r, p.ID)
			putCode, putBody = rec.Code, rec.Body.String()
		}()
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					panicked <- r
				}
			}()
			rec := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodDelete, "/api/projects/"+p.ID+"?confirm="+p.ID, nil)
			h.deleteProject(rec, r, p.ID)
			delCode, delBody = rec.Code, rec.Body.String()
		}()
		wg.Wait()
		select {
		case v := <-panicked:
			t.Fatalf("round %d: handler panicked: %v", i, v)
		default:
		}

		if delCode != http.StatusOK {
			t.Fatalf("round %d: delete = %d %s, want 200", i, delCode, delBody)
		}
		if putCode != http.StatusOK && putCode != http.StatusNotFound && putCode != http.StatusConflict {
			t.Fatalf("round %d: update = %d %s, want 200, 404 or 409", i, putCode, putBody)
		}
		if mgr.Get(p.ID) != nil {
			t.Fatalf("round %d: project survived the delete", i)
		}
		if _, err := os.Stat(p.Dir); !os.IsNotExist(err) {
			t.Fatalf("round %d: deleted directory still exists: %v", i, err)
		}
		if h.kit(p.ID) != nil {
			t.Fatalf("round %d: a canceled runtime was left registered", i)
		}
	}
}

func TestSettingsUpdateWhileDeleteRunsReportsBusy(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{NoDecider: true})
	p, err := mgr.Create("busy", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	release := p.LockLifecycle()
	defer release()
	type answer struct {
		code int
		body string
	}
	done := make(chan answer, 1)
	go func() {
		rec := httptest.NewRecorder()
		h.updateProject(rec, httptest.NewRequest(http.MethodPut,
			"/api/projects/"+p.ID, strings.NewReader(`{"reviews_disabled":false}`)), p.ID)
		done <- answer{code: rec.Code, body: rec.Body.String()}
	}()

	select {
	case got := <-done:
		if got.code != http.StatusConflict {
			t.Fatalf("update during a delete = %d %s, want 409", got.code, got.body)
		}
		if !strings.Contains(got.body, `"project_busy"`) {
			t.Fatalf("update during a delete answered %s, want code project_busy", got.body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("update blocked behind the delete's lifecycle lock instead of reporting busy")
	}
}

func TestSettingsUpdateAfterDeleteIs404(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{NoDecider: true})
	p, err := mgr.Create("gone", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.deleteProject(rec, httptest.NewRequest(http.MethodDelete,
		"/api/projects/"+p.ID+"?confirm="+p.ID, nil), p.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.updateProject(rec, httptest.NewRequest(http.MethodPut,
		"/api/projects/"+p.ID, strings.NewReader(`{"reviews_disabled":false}`)), p.ID)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("update of a deleted project = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(p.Dir); !os.IsNotExist(err) {
		t.Fatalf("deleted directory was recreated by the update: %v", err)
	}
}
