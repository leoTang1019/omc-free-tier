package automation

import (
	"context"
	"strings"
	"time"
)

// Status is the management-facing view of the automation engine. It never
// contains credential material.
type Status struct {
	Enabled      bool             `json:"enabled"`
	LoopRunning  bool             `json:"loop_running"`
	Timezone     string           `json:"timezone"`
	StateDir     string           `json:"state_dir"`
	RunOnStart   bool             `json:"run_on_start"`
	AccountDelay string           `json:"account_delay"`
	Now          time.Time        `json:"now"`
	Providers    []ProviderStatus `json:"providers"`
	Accounts     []AccountStatus  `json:"accounts,omitempty"`
	LastRuns     []RunRecord      `json:"last_runs,omitempty"`
	Error        string           `json:"error,omitempty"`
}

// ProviderStatus describes one registered provider and its job schedules.
type ProviderStatus struct {
	ID              string      `json:"id"`
	Name            string      `json:"name"`
	CredentialTypes []string    `json:"credential_types,omitempty"`
	Enabled         bool        `json:"enabled"`
	Jobs            []JobStatus `json:"jobs"`
}

// JobStatus describes one configured job.
type JobStatus struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	Schedule    string     `json:"schedule"`
	Enabled     bool       `json:"enabled"`
	OncePerDay  bool       `json:"once_per_day,omitempty"`
	MaxAttempts int        `json:"max_attempts,omitempty"`
	Timeout     string     `json:"timeout,omitempty"`
	NextRun     *time.Time `json:"next_run,omitempty"`
}

// AccountStatus describes one credential and the last run of each job.
type AccountStatus struct {
	Provider  string                      `json:"provider"`
	AuthID    string                      `json:"auth_id,omitempty"`
	AuthIndex string                      `json:"auth_index,omitempty"`
	Name      string                      `json:"name,omitempty"`
	Label     string                      `json:"label,omitempty"`
	Disabled  bool                        `json:"disabled,omitempty"`
	Jobs      map[string]JobAccountStatus `json:"jobs,omitempty"`
}

// JobAccountStatus pairs a job schedule with the last persisted run.
type JobAccountStatus struct {
	Enabled  bool       `json:"enabled"`
	Schedule string     `json:"schedule"`
	NextRun  *time.Time `json:"next_run,omitempty"`
	Last     *RunRecord `json:"last,omitempty"`
}

// Status builds a secret-free snapshot for management clients.
func (e *Engine) Status(ctx context.Context) Status {
	e.mu.Lock()
	cfg := cloneConfig(e.cfg)
	loc := e.loc
	now := e.now()
	source := e.source
	store := e.store
	loopRunning := e.loopRunning
	cfgErr := e.cfgErr
	stateErr := e.stateErr
	providers := make([]*engineProvider, 0, len(e.providerOrder))
	for _, id := range e.providerOrder {
		providers = append(providers, e.providers[id])
	}
	e.mu.Unlock()

	status := Status{
		Enabled:      cfg.Enabled,
		LoopRunning:  loopRunning,
		Timezone:     cfg.Timezone,
		StateDir:     store.Dir(),
		RunOnStart:   cfg.RunOnStart,
		AccountDelay: cfg.AccountDelay.String(),
		Now:          now.UTC(),
	}
	errorsList := make([]string, 0, 3)
	if cfgErr != "" {
		errorsList = append(errorsList, cfgErr)
	}
	if stateErr != nil {
		errorsList = append(errorsList, stateErr.Error())
	}
	if loadErr := store.LoadError(); loadErr != nil {
		errorsList = append(errorsList, loadErr.Error())
	}

	plans := map[string]map[string]scheduleSpec{}
	for _, ep := range providers {
		id := ep.provider.ID()
		pcfg := cfg.Providers[id]
		providerEnabled := pcfg.Enabled == nil || *pcfg.Enabled
		ps := ProviderStatus{
			ID:              id,
			Name:            ep.provider.Name(),
			CredentialTypes: append([]string(nil), ep.provider.CredentialTypes()...),
			Enabled:         providerEnabled,
		}
		plans[id] = map[string]scheduleSpec{}
		for _, jobID := range ep.order {
			spec := ep.jobs[jobID]
			jcfg := pcfg.Jobs[jobID]
			sched, err := compileSchedule(spec, jcfg)
			if err != nil {
				continue
			}
			plans[id][jobID] = sched
			jobEnabled := !(jcfg.Enabled != nil && !*jcfg.Enabled)
			js := JobStatus{
				ID:          jobID,
				Name:        spec.Name,
				Description: spec.Description,
				Schedule:    sched.label(),
				Enabled:     providerEnabled && jobEnabled,
				OncePerDay:  spec.OncePerDay,
				MaxAttempts: sched.maxAttempts,
			}
			if timeout := spec.Timeout; timeout > 0 {
				js.Timeout = timeout.String()
			}
			if cfg.Enabled && js.Enabled {
				next := nextRunAfter(sched, now, loc)
				js.NextRun = &next
			}
			ps.Jobs = append(ps.Jobs, js)
		}
		status.Providers = append(status.Providers, ps)
	}

	if source != nil {
		creds, err := source.List(ctx)
		if err != nil {
			errorsList = append(errorsList, "list credentials: "+err.Error())
		} else {
			for _, ep := range providers {
				id := ep.provider.ID()
				pcfg := cfg.Providers[id]
				providerEnabled := pcfg.Enabled == nil || *pcfg.Enabled
				types := typeSet(ep.provider.CredentialTypes())
				for _, rawCred := range creds {
					cred := normalizeCredential(rawCred, id)
					if !credentialMatchesType(cred, types) {
						continue
					}
					acct := AccountStatus{
						Provider:  id,
						AuthID:    cred.AuthID,
						AuthIndex: cred.AuthIndex,
						Name:      cred.Name,
						Label:     cred.Label,
						Disabled:  cred.Disabled,
						Jobs:      map[string]JobAccountStatus{},
					}
					for _, jobID := range ep.order {
						jcfg := pcfg.Jobs[jobID]
						sched := plans[id][jobID]
						jobEnabled := !(jcfg.Enabled != nil && !*jcfg.Enabled)
						last, has := store.Get(cred.Key(), jobID)
						item := JobAccountStatus{
							Enabled:  providerEnabled && jobEnabled,
							Schedule: sched.label(),
						}
						if cfg.Enabled && item.Enabled {
							next := nextAccountRun(sched, last, has, now, loc)
							item.NextRun = &next
						}
						if has {
							copyRec := last
							item.Last = &copyRec
						}
						acct.Jobs[jobID] = item
					}
					status.Accounts = append(status.Accounts, acct)
				}
			}
		}
	}
	runs := store.All()
	if len(runs) > 200 {
		runs = runs[:200]
	}
	status.LastRuns = runs
	status.Error = strings.Join(errorsList, "; ")
	return status
}
