package automation

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	stateFileName = "automation-state.json"
	stateVersion  = 1
	// maxStoredRecords bounds the state file. One record per account and job is
	// kept anyway; the cap protects against credentials that are repeatedly
	// re-created with new auth ids.
	maxStoredRecords = 2000
	maxRecordAge     = 60 * 24 * time.Hour
)

type persistedState struct {
	Version   int                  `json:"version"`
	UpdatedAt time.Time            `json:"updated_at"`
	Runs      map[string]RunRecord `json:"runs"`
}

// Store is the persistent last-run state shared by scheduled and manual runs.
// Writes are atomic and the file is kept private (0600) because run details
// include account labels even though they never include credentials.
type Store struct {
	mu      sync.Mutex
	dir     string
	path    string
	runs    map[string]RunRecord
	loadErr error
	now     func() time.Time
}

// NewStore opens (or creates on first write) the state file in dir.
func NewStore(dir string) (*Store, error) {
	s := &Store{
		runs: map[string]RunRecord{},
		now:  time.Now,
	}
	if err := s.SetDir(dir); err != nil {
		return nil, err
	}
	return s, nil
}

// SetDir moves the store to dir, loading existing state when present. When the
// destination is empty but the current store already has records, the current
// records are carried over. This lets the engine start before the host reports
// its auth directory and later move into it without losing run history.
func (s *Store) SetDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return fmt.Errorf("automation state directory is empty")
	}
	clean, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolve automation state directory: %w", err)
	}
	if err := os.MkdirAll(clean, 0o700); err != nil {
		return fmt.Errorf("create automation state directory: %w", err)
	}
	_ = os.Chmod(clean, 0o700)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir == clean {
		return nil
	}
	carried := make(map[string]RunRecord, len(s.runs))
	for k, v := range s.runs {
		carried[k] = v
	}
	next := make(map[string]RunRecord)
	path := filepath.Join(clean, stateFileName)
	loadErr := error(nil)
	if raw, errRead := os.ReadFile(path); errRead == nil {
		var doc persistedState
		if errJSON := json.Unmarshal(raw, &doc); errJSON != nil {
			loadErr = fmt.Errorf("automation state file is invalid; starting fresh: %w", errJSON)
		} else {
			for k, rec := range doc.Runs {
				next[k] = rec
			}
		}
	} else if !os.IsNotExist(errRead) {
		loadErr = fmt.Errorf("read automation state: %w", errRead)
	}
	if len(next) == 0 && len(carried) > 0 {
		next = carried
	}
	s.dir = clean
	s.path = path
	s.runs = next
	s.loadErr = loadErr
	if len(carried) > 0 && len(next) > 0 {
		// Best-effort carry-over; a later Put will retry the write.
		_ = s.saveLocked()
	}
	return nil
}

// Dir returns the directory currently backing the store.
func (s *Store) Dir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dir
}

// LoadError reports a non-fatal problem encountered while reading state.
func (s *Store) LoadError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadErr
}

func recordKey(credentialKey, jobID string) string {
	return strings.TrimSpace(credentialKey) + "|" + strings.TrimSpace(jobID)
}

// Get returns the last record for one credential and job.
func (s *Store) Get(credentialKey, jobID string) (RunRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.runs[recordKey(credentialKey, jobID)]
	return rec, ok
}

// All returns a copy of every stored record, most recently updated first.
func (s *Store) All() []RunRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]RunRecord, 0, len(s.runs))
	for _, rec := range s.runs {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].FinishedAt.Equal(out[j].FinishedAt) {
			return out[i].FinishedAt.After(out[j].FinishedAt)
		}
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		if out[i].Job != out[j].Job {
			return out[i].Job < out[j].Job
		}
		return out[i].Account < out[j].Account
	})
	return out
}

// Put stores one run record and flushes state to disk.
func (s *Store) Put(credentialKey string, rec RunRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec.Provider == "" {
		rec.Provider = strings.SplitN(credentialKey, ":", 2)[0]
	}
	s.runs[recordKey(credentialKey, rec.Job)] = rec
	s.pruneLocked()
	return s.saveLocked()
}

func (s *Store) pruneLocked() {
	cutoff := s.now().UTC().Add(-maxRecordAge)
	for k, rec := range s.runs {
		ref := rec.FinishedAt
		if ref.IsZero() {
			ref = rec.StartedAt
		}
		if !ref.IsZero() && ref.Before(cutoff) {
			delete(s.runs, k)
		}
	}
	if len(s.runs) <= maxStoredRecords {
		return
	}
	type pair struct {
		key string
		at  time.Time
	}
	items := make([]pair, 0, len(s.runs))
	for k, rec := range s.runs {
		items = append(items, pair{key: k, at: rec.FinishedAt})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].at.Before(items[j].at) })
	for _, item := range items[:len(items)-maxStoredRecords] {
		delete(s.runs, item.key)
	}
}

func (s *Store) saveLocked() error {
	if s.dir == "" || s.path == "" {
		return nil
	}
	doc := persistedState{
		Version:   stateVersion,
		UpdatedAt: s.now().UTC(),
		Runs:      s.runs,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode automation state: %w", err)
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(s.dir, ".automation-state-*.tmp")
	if err != nil {
		return fmt.Errorf("create automation state temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	_ = tmp.Chmod(0o600)
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return fmt.Errorf("write automation state: %w", err)
	}
	if closeErr != nil {
		return fmt.Errorf("close automation state: %w", closeErr)
	}
	if err = os.Rename(tmpName, s.path); err != nil {
		// Windows can refuse a rename over an existing file; fall back to a
		// replace that still never leaves a half-written state file behind.
		if removeErr := os.Remove(s.path); removeErr == nil || os.IsNotExist(removeErr) {
			if err = os.Rename(tmpName, s.path); err == nil {
				cleanup = false
				_ = os.Chmod(s.path, 0o600)
				return nil
			}
		}
		return fmt.Errorf("replace automation state: %w", err)
	}
	cleanup = false
	_ = os.Chmod(s.path, 0o600)
	return nil
}
