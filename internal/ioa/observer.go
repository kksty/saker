package ioa

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

type Refs struct {
	Messages []string `json:"messages,omitempty"`
	Nodes    []string `json:"nodes,omitempty"`
}

type Record struct {
	Seq          int64          `json:"seq"`
	Envelope     *Envelope      `json:"envelope,omitempty"`
	IOAMessageID string         `json:"ioa_message_id"`
	Sender       string         `json:"sender,omitempty"`
	CreatedAt    string         `json:"created_at,omitempty"`
	Content      map[string]any `json:"content,omitempty"`
	Refs         *Refs          `json:"refs,omitempty"`
	ObservedAt   time.Time      `json:"observed_at"`
	Error        string         `json:"error,omitempty"`
	Notify       bool           `json:"notify,omitempty"`
	ObserverID   string         `json:"observer_id,omitempty"`
}

func (r Record) Key() string {
	if r.Envelope != nil && r.Envelope.ID != "" {
		return r.Envelope.ID
	}
	return "ioa:" + r.IOAMessageID
}

type Observer struct {
	OnRecord func(Record) error
	client   *Client
	dir      string

	mu          sync.Mutex
	cursor      string
	seq         int64
	seen        map[string]bool
	initialized bool
	startedAt   time.Time
	observerID  string
	notified    int64
	pending     []Record
}

func NewObserver(client *Client, dir string) (*Observer, error) {
	if client == nil {
		return nil, errors.New("IOA observer needs a client")
	}
	if dir == "" {
		return nil, errors.New("IOA observer needs a state directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	o := &Observer{client: client, dir: dir, seen: make(map[string]bool), startedAt: time.Now().UTC(), observerID: fmt.Sprintf("%x", sha256.Sum256([]byte(abs)))}
	ack, err := os.ReadFile(o.notificationPath())
	if err == nil {
		o.notified, err = strconv.ParseInt(string(ack), 10, 64)
		if err != nil || o.notified < 0 {
			return nil, fmt.Errorf("invalid IOA notification checkpoint %q", ack)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	cursor, err := os.ReadFile(o.cursorPath())
	if err == nil {
		o.cursor = string(cursor)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := o.load(); err != nil {
		return nil, err
	}
	return o, nil
}

func (o *Observer) cursorPath() string {
	return filepath.Join(o.dir, "cursor")
}

func (o *Observer) logPath() string {
	return filepath.Join(o.dir, "events.jsonl")
}

func (o *Observer) notificationPath() string {
	return filepath.Join(o.dir, "notified")
}

func (o *Observer) Cursor() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.cursor
}

func (o *Observer) Records() ([]Record, error) {
	return ReadRecords(o.dir)
}

func ReadRecords(dir string) ([]Record, error) {
	f, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var out []Record
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	for scanner.Scan() {
		var rec Record
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			continue
		}
		out = append(out, rec)
	}
	return out, scanner.Err()
}

func (o *Observer) load() error {
	f, err := os.Open(o.logPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	for scanner.Scan() {
		var rec Record
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			continue
		}
		o.seen[rec.Key()] = true
		if rec.Seq > o.seq {
			o.seq = rec.Seq
		}
		if rec.Notify && rec.Error == "" && rec.Seq > o.notified {
			o.pending = append(o.pending, rec)
		}
	}
	return scanner.Err()
}

func (o *Observer) Step(ctx context.Context) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.notifyPending(); err != nil {
		return 0, err
	}
	previousCursor := o.cursor
	limit := 200
	if previousCursor == "" {
		limit = 0
	}
	messages, err := o.client.Read(ctx, previousCursor, limit)
	recovered := false
	if errors.Is(err, ErrCursorGone) && previousCursor != "" {
		messages, err = o.client.Read(ctx, "", 0)
		if err != nil {
			return 0, fmt.Errorf("IOA 游标恢复失败（保留原游标）：%w", err)
		}
		o.cursor = ""
		recovered = true
	}
	if err != nil {
		return 0, err
	}
	added := 0
	for _, msg := range messages {
		env, parseErr := ParseEnvelope(msg.Meta)
		if env == nil && parseErr == nil {
			o.cursor = msg.ID
			continue
		}
		rec := Record{
			Seq: o.seq + 1, Envelope: env, IOAMessageID: msg.ID, Sender: msg.Sender,
			CreatedAt: msg.CreatedAt, Content: msg.Content, Refs: observedRefs(msg.Refs),
			ObservedAt: time.Now().UTC(),
		}
		if parseErr != nil {
			rec.Error = parseErr.Error()
		}
		if o.seen[rec.Key()] {
			o.cursor = msg.ID
			continue
		}
		created, createdErr := time.Parse(time.RFC3339Nano, rec.CreatedAt)
		live := o.initialized || (!o.startedAt.IsZero() && createdErr == nil && !created.Before(o.startedAt))
		rec.Notify = live && !recovered && rec.Error == ""
		rec.ObserverID = o.observerID
		if err := o.append(rec); err != nil {
			return added, err
		}
		o.seen[rec.Key()] = true
		o.seq = rec.Seq
		added++
		o.cursor = msg.ID
		if rec.Notify {
			o.pending = append(o.pending, rec)
		}
		if err := o.notifyPending(); err != nil {
			return added, err
		}
	}
	if err := o.saveCursor(); err != nil {
		return added, err
	}
	if recovered {
		log.Printf("ioa observer: 游标 %s 已失效；已重新读取现存历史并保留去重，新增 %d 条观察，当前游标 %s", previousCursor, added, o.cursor)
	}
	o.initialized = true
	return added, nil
}

func (o *Observer) notifyPending() error {
	for len(o.pending) > 0 && o.OnRecord != nil {
		rec := o.pending[0]
		if err := o.OnRecord(rec); err != nil {
			return fmt.Errorf("notify IOA record %s: %w", rec.Key(), err)
		}
		if err := saveCheckpoint(o.notificationPath(), strconv.FormatInt(rec.Seq, 10)); err != nil {
			return err
		}
		o.notified = rec.Seq
		o.pending = o.pending[1:]
	}
	return nil
}

func (o *Observer) Run(ctx context.Context, interval time.Duration, onError func(error)) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if _, err := o.Step(ctx); err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func observedRefs(in *refs) *Refs {
	if in == nil || (len(in.Messages) == 0 && len(in.Nodes) == 0) {
		return nil
	}
	out := &Refs{}
	if len(in.Messages) > 0 {
		out.Messages = append([]string(nil), in.Messages...)
	}
	if len(in.Nodes) > 0 {
		out.Nodes = append([]string(nil), in.Nodes...)
	}
	return out
}

func (o *Observer) append(rec Record) error {
	line, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("encode IOA record: %w", err)
	}
	f, err := os.OpenFile(o.logPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func (o *Observer) saveCursor() error {
	return saveCheckpoint(o.cursorPath(), o.cursor)
}

func saveCheckpoint(path, value string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(value), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
