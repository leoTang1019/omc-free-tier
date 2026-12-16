// Package automation provides a provider-agnostic scheduling and execution
// framework for recurring free-service account jobs such as daily check-in,
// task reward claiming, and growth-center rewards.
//
// A vendor integration implements Provider and is registered with an Engine.
// The engine owns scheduling, per-account serialization, persistent run state,
// and management-facing status; providers only implement their own API calls.
package automation

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

const (
	StatusOK      = "ok"
	StatusSkipped = "skipped"
	StatusPartial = "partial"
	StatusFailed  = "failed"
)

// Credential is one account credential discovered from the host.
type Credential struct {
	Provider  string `json:"provider,omitempty"`
	AuthID    string `json:"auth_id,omitempty"`
	AuthIndex string `json:"auth_index,omitempty"`
	Name      string `json:"name,omitempty"`
	Label     string `json:"label,omitempty"`
	Type      string `json:"type,omitempty"`
	Disabled  bool   `json:"disabled,omitempty"`
	Raw       []byte `json:"-"`
}

// Key returns the stable identity used by the persistent run store.
func (c Credential) Key() string {
	part := strings.TrimSpace(c.AuthID)
	if part == "" {
		part = strings.TrimSpace(c.AuthIndex)
	}
	if part == "" {
		part = strings.TrimSpace(c.Name)
	}
	if part == "" {
		part = strings.TrimSpace(c.Label)
	}
	return strings.TrimSpace(c.Provider) + ":" + part
}

// Ref is the secret-free account identity exposed through management APIs.
func (c Credential) Ref() AccountRef {
	return AccountRef{
		AuthID:    c.AuthID,
		AuthIndex: c.AuthIndex,
		Name:      c.Name,
		Label:     c.Label,
	}
}

// CredentialSource lists credentials and persists rotated credentials.
type CredentialSource interface {
	List(ctx context.Context) ([]Credential, error)
	Save(ctx context.Context, cred Credential, raw []byte) error
}

// CredentialLoader optionally returns a fresh copy of one credential. The
// engine calls it before every run so a token rotated by the host while the
// plugin was idle is never overwritten with a stale copy.
type CredentialLoader interface {
	Load(ctx context.Context, cred Credential) (Credential, error)
}

// JobSpec describes one kind of automation job a provider implements.
type JobSpec struct {
	ID              string
	Name            string
	Description     string
	DefaultAt       []string
	DefaultInterval time.Duration
	OncePerDay      bool
	MaxAttempts     int
	RetryBackoff    []time.Duration
	Timeout         time.Duration
}

// Provider is a vendor integration.
type Provider interface {
	ID() string
	Name() string
	CredentialTypes() []string
	Jobs() []JobSpec
	Run(ctx context.Context, job JobSpec, env *Env) (Result, error)
}

// Env carries the per-run context handed to a provider.
type Env struct {
	Credential Credential
	Now        time.Time
	Location   *time.Location
	HTTP       *http.Client
	// Reload fetches the latest persisted credential from the host.
	Reload func(context.Context) (Credential, error)
	// Save persists a rotated credential. Providers must never log raw bytes.
	Save func(context.Context, []byte) error
	Logf func(level, format string, args ...any)
}

// Result is the outcome a provider reports for one account and job.
type Result struct {
	Status  string  `json:"status"`
	Summary string  `json:"summary"`
	Credits float64 `json:"credits,omitempty"`
	Details any     `json:"details,omitempty"`
}

// Normalized fills in defaults so providers can leave a field empty.
func (r Result) Normalized() Result {
	if r.Status == "" {
		r.Status = StatusOK
	}
	if r.Status == StatusOK && r.Summary == "" {
		r.Summary = "completed"
	}
	if r.Summary == "" {
		r.Summary = r.Status
	}
	return r
}

// JobConfig is one configured job override.
type JobConfig struct {
	Enabled  *bool         `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	At       []string      `json:"at,omitempty" yaml:"at,omitempty"`
	Interval time.Duration `json:"interval,omitempty" yaml:"interval,omitempty"`
}

// ProviderConfig configures one provider.
type ProviderConfig struct {
	Enabled *bool                `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Jobs    map[string]JobConfig `json:"jobs,omitempty" yaml:"jobs,omitempty"`
}

// Config controls the engine and its schedules.
type Config struct {
	Enabled      bool
	Timezone     string
	RunOnStart   bool
	AccountDelay time.Duration
	StateDir     string
	Providers    map[string]ProviderConfig
}

// AccountRef is the public account identity carried in run outcomes.
type AccountRef struct {
	AuthID    string `json:"auth_id,omitempty"`
	AuthIndex string `json:"auth_index,omitempty"`
	Name      string `json:"name,omitempty"`
	Label     string `json:"label,omitempty"`
}

// RunRecord is the persisted last-run state for one account and job.
type RunRecord struct {
	Provider    string          `json:"provider"`
	AuthID      string          `json:"auth_id,omitempty"`
	AuthIndex   string          `json:"auth_index,omitempty"`
	Account     string          `json:"account,omitempty"`
	Type        string          `json:"type,omitempty"`
	Job         string          `json:"job"`
	SlotDay     string          `json:"slot_day,omitempty"`
	Slot        string          `json:"slot,omitempty"`
	SuccessDay  string          `json:"success_day,omitempty"`
	Status      string          `json:"status"`
	Summary     string          `json:"summary,omitempty"`
	Credits     float64         `json:"credits,omitempty"`
	Details     json.RawMessage `json:"details,omitempty"`
	Attempts    int             `json:"attempts,omitempty"`
	StartedAt   time.Time       `json:"started_at,omitempty"`
	FinishedAt  time.Time       `json:"finished_at,omitempty"`
	NextRetryAt time.Time       `json:"next_retry_at,omitempty"`
	Error       string          `json:"error,omitempty"`
}

// Outcome is returned for one account and job executed by RunNow.
type Outcome struct {
	Provider   string     `json:"provider"`
	Job        string     `json:"job"`
	Account    AccountRef `json:"account"`
	Status     string     `json:"status"`
	Summary    string     `json:"summary"`
	Credits    float64    `json:"credits,omitempty"`
	Details    any        `json:"details,omitempty"`
	Error      string     `json:"error,omitempty"`
	Attempts   int        `json:"attempts,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt time.Time  `json:"finished_at"`
}

// RunFilter selects which providers, jobs, and accounts RunNow executes.
type RunFilter struct {
	Provider string
	Job      string
	Account  string
	// IncludeDisabled lets a named account run even when the host reports its
	// credential as disabled.
	IncludeDisabled bool
}
