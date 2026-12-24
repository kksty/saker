package collab

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

type Identity struct {
	Token         string    `json:"token"`
	ProjectID     string    `json:"project_id"`
	ParticipantID string    `json:"participant_id"`
	IntentID      string    `json:"intent_id"`
	RunID         string    `json:"run_id"`
	Generation    int       `json:"generation"`
	APIBase       string    `json:"api_base"`
	ExpiresAt     time.Time `json:"expires_at"`
}

const CommanderID = "commander"

const OperatorID = "operator"

func ParticipantID(intentID string) string { return "pt_" + intentID }

func IntentIDFromParticipant(participant string) (string, bool) {
	const prefix = "pt_"
	if len(participant) <= len(prefix) || participant[:len(prefix)] != prefix {
		return "", false
	}
	return participant[len(prefix):], true
}

type ReadOnlyCredential struct {
	ProjectID string
	RunID     string
	ExpiresAt time.Time
}

type Registry struct {
	ttl time.Duration

	mu         sync.RWMutex
	byHash     map[[32]byte]Identity
	byRun      map[string][][32]byte
	readByHash map[[32]byte]ReadOnlyCredential
	readByRun  map[string][][32]byte
}

func NewRegistry(ttl time.Duration) *Registry {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return &Registry{
		ttl:        ttl,
		byHash:     map[[32]byte]Identity{},
		byRun:      map[string][][32]byte{},
		readByHash: map[[32]byte]ReadOnlyCredential{},
		readByRun:  map[string][][32]byte{},
	}
}

func (r *Registry) IssueReadOnly(projectID, runID string) (string, error) {
	if r == nil {
		return "", errors.New("协作身份未启用")
	}
	if projectID == "" || runID == "" {
		return "", errors.New("只读凭证缺少 project/run")
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw[:])
	key := sha256.Sum256([]byte(token))
	r.mu.Lock()
	r.readByHash[key] = ReadOnlyCredential{ProjectID: projectID, RunID: runID, ExpiresAt: time.Now().Add(r.ttl)}
	r.readByRun[runID] = append(r.readByRun[runID], key)
	r.mu.Unlock()
	return token, nil
}

func (r *Registry) ResolveReadOnly(token string) (ReadOnlyCredential, bool) {
	if r == nil || token == "" {
		return ReadOnlyCredential{}, false
	}
	key := sha256.Sum256([]byte(token))
	r.mu.RLock()
	cred, ok := r.readByHash[key]
	r.mu.RUnlock()
	if !ok {
		return ReadOnlyCredential{}, false
	}
	if !cred.ExpiresAt.IsZero() && time.Now().After(cred.ExpiresAt) {
		r.mu.Lock()
		delete(r.readByHash, key)
		r.mu.Unlock()
		return ReadOnlyCredential{}, false
	}
	return cred, true
}

func (r *Registry) Issue(in Identity) (Identity, error) {
	if r == nil {
		return Identity{}, errors.New("协作身份未启用")
	}
	if in.ProjectID == "" || in.ParticipantID == "" || in.RunID == "" {
		return Identity{}, errors.New("协作身份缺少 project/participant/run")
	}
	if in.IntentID == "" && in.ParticipantID != CommanderID {
		return Identity{}, errors.New("协作身份缺少 intent")
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return Identity{}, err
	}
	in.Token = hex.EncodeToString(raw[:])
	in.ExpiresAt = time.Now().Add(r.ttl)
	key := sha256.Sum256([]byte(in.Token))
	r.mu.Lock()
	r.byHash[key] = in
	r.byRun[in.RunID] = append(r.byRun[in.RunID], key)
	r.mu.Unlock()
	return in, nil
}

func (r *Registry) Resolve(token string) (Identity, bool) {
	if r == nil || token == "" {
		return Identity{}, false
	}
	key := sha256.Sum256([]byte(token))
	r.mu.RLock()
	in, ok := r.byHash[key]
	r.mu.RUnlock()
	if !ok {
		return Identity{}, false
	}
	if !in.ExpiresAt.IsZero() && time.Now().After(in.ExpiresAt) {
		r.revokeHash(key)
		return Identity{}, false
	}
	return in, true
}

func (r *Registry) Adopt(token, runID string, generation int) bool {
	if r == nil || token == "" || runID == "" {
		return false
	}
	key := sha256.Sum256([]byte(token))
	r.mu.Lock()
	defer r.mu.Unlock()
	in, ok := r.byHash[key]
	if !ok {
		return false
	}
	old := in.RunID
	in.RunID, in.Generation = runID, generation
	r.byHash[key] = in
	if old == runID {
		return true
	}
	if keys := r.byRun[old]; len(keys) > 0 {
		kept := keys[:0]
		for _, k := range keys {
			if k != key {
				kept = append(kept, k)
			}
		}
		if len(kept) == 0 {
			delete(r.byRun, old)
		} else {
			r.byRun[old] = kept
		}
	}
	r.byRun[runID] = append(r.byRun[runID], key)
	return true
}

func (r *Registry) RevokeRun(runID string) {
	if r == nil || runID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	keys := append([][32]byte(nil), r.byRun[runID]...)
	delete(r.byRun, runID)
	for _, key := range keys {
		delete(r.byHash, key)
	}
	readKeys := append([][32]byte(nil), r.readByRun[runID]...)
	delete(r.readByRun, runID)
	for _, key := range readKeys {
		delete(r.readByHash, key)
	}
}

func (r *Registry) revokeHash(key [32]byte) {
	r.mu.Lock()
	delete(r.byHash, key)
	r.mu.Unlock()
}
