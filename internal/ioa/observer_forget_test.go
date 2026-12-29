package ioa

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestForgetRecordsRewritesTheLogAndKeepsUnrelatedAndMalformedLines(t *testing.T) {
	dir := t.TempDir()
	var body []byte
	for _, rec := range []Record{
		{Seq: 1, IOAMessageID: "m-1", Envelope: &Envelope{ID: "evt-1"}},
		{Seq: 2, IOAMessageID: "m-keep", Envelope: &Envelope{ID: "evt-keep"}},
		{Seq: 3, IOAMessageID: "m-3", Envelope: &Envelope{ID: "evt-3"}},
	} {
		line, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		body = append(body, line...)
		body = append(body, '\n')
	}
	body = append(body, []byte("not-json\n")...)
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), body, 0o644); err != nil {
		t.Fatal(err)
	}

	removed, err := ForgetRecords(dir, func(rec Record) bool {
		return rec.Envelope != nil && rec.Envelope.ID != "evt-keep"
	})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("removed records = %d, want 2", removed)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	want := ""
	line, _ := json.Marshal(Record{Seq: 2, IOAMessageID: "m-keep", Envelope: &Envelope{ID: "evt-keep"}})
	want = string(line) + "\nnot-json\n"
	if string(raw) != want {
		t.Fatalf("filtered log = %q, want %q", raw, want)
	}
	records, err := ReadRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].IOAMessageID != "m-keep" {
		t.Fatalf("records after cleanup = %+v", records)
	}
	reopened, err := NewObserver(&Client{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reopened.seen["evt-1"] || !reopened.seen["evt-3"] {
		t.Fatalf("removed keys were not remembered across restart: %+v", reopened.seen)
	}
	if reopened.seq != 3 {
		t.Fatalf("observation sequence after removing the newest record = %d, want the persisted floor 3", reopened.seq)
	}
}

func TestObserverForgetDropsPendingNotificationsForRemovedRecords(t *testing.T) {
	dir := t.TempDir()
	var body []byte
	for _, rec := range []Record{
		{Seq: 1, IOAMessageID: "m-1", Envelope: &Envelope{ID: "evt-1"}, Notify: true},
		{Seq: 2, IOAMessageID: "m-keep", Envelope: &Envelope{ID: "evt-keep"}, Notify: true},
	} {
		line, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		body = append(body, line...)
		body = append(body, '\n')
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	observer, err := NewObserver(&Client{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := observer.Forget(func(rec Record) bool {
		return rec.Envelope != nil && rec.Envelope.ID == "evt-1"
	})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 || len(observer.pending) != 1 || observer.pending[0].IOAMessageID != "m-keep" {
		t.Fatalf("removed=%d pending=%+v, want only m-keep", removed, observer.pending)
	}
}

func TestTombstonedRecordStaysHiddenWhenTheLogRewriteDidNotHappen(t *testing.T) {
	dir := t.TempDir()
	var body []byte
	for _, rec := range []Record{
		{Seq: 1, IOAMessageID: "m-forgotten", Envelope: &Envelope{ID: "evt-forgotten"}, Notify: true},
		{Seq: 2, IOAMessageID: "m-kept", Envelope: &Envelope{ID: "evt-kept"}, Notify: true},
	} {
		line, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		body = append(body, line...)
		body = append(body, '\n')
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := appendForgottenKeys(dir, []string{"evt-forgotten"}); err != nil {
		t.Fatal(err)
	}
	records, err := ReadRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].IOAMessageID != "m-kept" {
		t.Fatalf("raw records after tombstone = %+v, want only m-kept", records)
	}
	observer, err := NewObserver(&Client{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(observer.pending) != 1 || observer.pending[0].IOAMessageID != "m-kept" ||
		!observer.seen["evt-forgotten"] || observer.seq != 2 {
		t.Fatalf("observer after tombstone: seq=%d seen=%v pending=%+v", observer.seq, observer.seen, observer.pending)
	}
}
