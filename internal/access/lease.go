package access

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/store"
)

type BrowserLease struct {
	ID         string    `json:"id"`
	Owner      string    `json:"owner"`
	RunID      string    `json:"run_id,omitempty"`
	IntentID   string    `json:"intent_id,omitempty"`
	Generation int       `json:"generation,omitempty"`
	AcquiredAt time.Time `json:"acquired_at"`
	Note       string    `json:"note,omitempty"`
	State      string    `json:"state"`
	Busy       bool      `json:"busy,omitempty"`
}

var ErrLeaseHeld = errors.New("浏览器现场已被其他持有者占用")

var ErrLeaseIdentity = errors.New("占用者身份不完整")

func readLease(dir string) (*BrowserLease, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "lease.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var lease BrowserLease
	if err := json.Unmarshal(raw, &lease); err != nil {
		return nil, fmt.Errorf("浏览器占用记录损坏：%w", err)
	}
	if lease.ID == "" || lease.Owner == "" || lease.AcquiredAt.IsZero() || lease.State != "held" {
		return nil, fmt.Errorf("浏览器占用记录无效，不能假定现场空闲")
	}
	return &lease, nil
}

func sameHolder(a, b BrowserLease) bool {
	return a.Owner == b.Owner && a.RunID == b.RunID && a.IntentID == b.IntentID
}

func validateHolder(owner BrowserLease) error {
	if strings.TrimSpace(owner.Owner) == "" {
		return fmt.Errorf("%w：缺少占用者", ErrLeaseIdentity)
	}
	if (owner.RunID == "") != (owner.IntentID == "") {
		return fmt.Errorf("%w：执行者占用必须同时给出 run 与 intent", ErrLeaseIdentity)
	}
	if owner.RunID != "" && collab.RoleOf(owner.Owner) != collab.RoleExecutor {
		return fmt.Errorf("%w：执行者占用的 owner 必须是参与者 id", ErrLeaseIdentity)
	}
	return nil
}

func AcquireBrowser(cases, id string, owner BrowserLease) (BrowserLease, error) {
	entry, err := Get(cases, id)
	if err != nil {
		return BrowserLease{}, err
	}
	if entry.Kind != "browser" {
		return BrowserLease{}, fmt.Errorf("只有浏览器现场需要占用")
	}
	if err := validateHolder(owner); err != nil {
		return BrowserLease{}, err
	}
	if entry.Lease != nil {
		lease := *entry.Lease
		if sameHolder(lease, owner) {
			return lease, nil
		}
		return BrowserLease{}, fmt.Errorf("%w（%s）", ErrLeaseHeld, lease.Owner)
	}
	owner.ID, owner.State, owner.AcquiredAt = store.NewID("bl"), "held", time.Now()
	dir, _ := path(cases, id)
	raw, err := json.Marshal(owner)
	if err != nil {
		return BrowserLease{}, err
	}
	f, err := os.CreateTemp(dir, ".lease-*")
	if err != nil {
		return BrowserLease{}, err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return BrowserLease{}, err
	}
	if _, err := f.Write(raw); err != nil {
		f.Close()
		return BrowserLease{}, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return BrowserLease{}, err
	}
	if err := f.Close(); err != nil {
		return BrowserLease{}, err
	}
	if err := os.Rename(f.Name(), filepath.Join(dir, "lease.json")); err != nil {
		return BrowserLease{}, err
	}
	return owner, nil
}

func ReleaseBrowser(cases, id, leaseID string, owner BrowserLease) error {
	entry, err := Get(cases, id)
	if err != nil {
		return err
	}
	lease := entry.Lease
	if lease == nil || leaseID == "" || lease.ID != leaseID || !sameHolder(*lease, owner) {
		return fmt.Errorf("占用凭据或持有者已变化，请刷新")
	}
	dir, _ := path(cases, id)
	return os.Remove(filepath.Join(dir, "lease.json"))
}
