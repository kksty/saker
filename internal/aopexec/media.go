package aopexec

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/executor"
)

const (
	MediaDir = ".saker/media"

	MaxMediaBytes = 8 << 20

	MaxMediaTotalBytes = 64 << 20

	MediaKind = "media"
)

type Media struct {
	Path     string `json:"path"`
	MIMEType string `json:"mime,omitempty"`
	Bytes    int    `json:"bytes"`
}

func PreserveMedia(workdir string, ev *pb.Event) ([]Media, error) {
	return preserveMedia(workdir, ev, MaxMediaBytes, MaxMediaTotalBytes)
}

func preserveMedia(workdir string, ev *pb.Event, maxItem, maxTotal int) ([]Media, error) {
	if strings.TrimSpace(workdir) == "" {
		return nil, errors.New("保全媒体需要工作目录")
	}
	contents := eventMedia(ev)
	if len(contents) == 0 {
		return nil, nil
	}
	eventID := mediaEventID(ev.GetId())
	var (
		kept  []Media
		errs  []error
		total int
	)
	for index, media := range contents {
		resource := media.GetResource()
		data := resource.GetData()
		if len(data) == 0 {
			continue
		}
		if len(data) > maxItem {
			errs = append(errs, fmt.Errorf("媒体 #%d 超过单条上限 %d 字节（实际 %d）", index, maxItem, len(data)))
			continue
		}
		if total+len(data) > maxTotal {
			errs = append(errs, fmt.Errorf("媒体 #%d 超过本次保全总量上限 %d 字节（已保全 %d）", index, maxTotal, total))
			continue
		}
		mime := strings.TrimSpace(resource.GetMediaType())
		name := fmt.Sprintf("%s-%d%s", eventID, index, mediaExtension(mime, resource.GetFilename()))
		rel := filepath.Join(MediaDir, name)
		if err := writeMediaFile(filepath.Join(workdir, rel), data); err != nil {
			errs = append(errs, fmt.Errorf("写入媒体 %s：%w", filepath.ToSlash(rel), err))
			continue
		}
		total += len(data)
		kept = append(kept, Media{Path: filepath.ToSlash(rel), MIMEType: mime, Bytes: len(data)})
	}
	return kept, errors.Join(errs...)
}

func (m Media) Event(source *pb.Event) executor.Event {
	raw, _ := json.Marshal(m)
	at := time.Now()
	if ts := source.GetEmittedAt(); ts != nil && ts.IsValid() {
		at = ts.AsTime()
	}
	return executor.Event{
		ID:        source.GetId(),
		TurnID:    source.GetTurnId(),
		SessionID: source.GetSessionId(),
		Kind:      MediaKind,
		At:        at,
		Text:      m.Path,
		Raw:       raw,
	}
}

func eventMedia(ev *pb.Event) []*pb.MediaContent {
	if ev == nil {
		return nil
	}
	switch payload := ev.GetPayload().(type) {
	case *pb.Event_Message:
		return contentMedia(payload.Message.GetContent())
	case *pb.Event_ToolResult:
		return contentMedia(payload.ToolResult.GetOutput())
	}
	return nil
}

func contentMedia(contents []*pb.Content) []*pb.MediaContent {
	var out []*pb.MediaContent
	for _, content := range contents {
		if content == nil {
			continue
		}
		if media := content.GetMedia(); media != nil {
			out = append(out, media)
		}
		if result := content.GetToolResult(); result != nil {
			out = append(out, contentMedia(result.GetOutput())...)
		}
	}
	return out
}

func mediaEventID(id string) string {
	id = strings.TrimSpace(id)
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" {
		return "event"
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

var mediaExtensions = map[string]string{
	"image/png":        ".png",
	"image/jpeg":       ".jpg",
	"image/gif":        ".gif",
	"image/webp":       ".webp",
	"image/bmp":        ".bmp",
	"image/tiff":       ".tiff",
	"image/svg+xml":    ".svg",
	"audio/mpeg":       ".mp3",
	"audio/wav":        ".wav",
	"audio/x-wav":      ".wav",
	"audio/ogg":        ".ogg",
	"audio/mp4":        ".m4a",
	"video/mp4":        ".mp4",
	"video/webm":       ".webm",
	"application/pdf":  ".pdf",
	"application/json": ".json",
	"text/plain":       ".txt",
	"text/html":        ".html",
}

func mediaExtension(mimeType, filename string) string {
	base := strings.ToLower(strings.TrimSpace(strings.SplitN(mimeType, ";", 2)[0]))
	if ext, ok := mediaExtensions[base]; ok {
		return ext
	}
	if ext := safeExtension(filepath.Ext(filename)); ext != "" {
		return ext
	}
	if slash := strings.IndexByte(base, '/'); slash >= 0 {
		if ext := safeExtension("." + base[slash+1:]); ext != "" {
			return ext
		}
	}
	return ".bin"
}

func safeExtension(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	if len(ext) < 2 || len(ext) > 11 {
		return ""
	}
	for _, r := range ext[1:] {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return ""
		}
	}
	return ext
}

func writeMediaFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".media-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
