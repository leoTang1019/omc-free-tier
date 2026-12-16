package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultJobTimeout = 90 * time.Second
	loopInterval      = 20 * time.Second
)

// Options carries dependency overrides for an Engine. Zero values use safe
// production defaults; tests inject a fake clock, logger, and HTTP client.
type Options struct {
	HTTPClient      *http.Client
	Now             func() time.Time
	Logger          func(level, format string, args ...any)
	DefaultStateDir string
}

type engineProvider struct {
	provider Provider
	jobs     map[string]JobSpec
	order    []string
}

// Engine schedules providers, serializes work per account, persists run state,
// and exposes status for the management API.
type Engine struct {
	mu            sync.Mutex
	providers     map[string]*engineProvider
	providerOrder []string
	source        CredentialSource
	store         *Store
	cfg           Config
	loc           *time.Location
	httpClient    *http.Client
	now           func() time.Time
	logf          func(level, format string, args ...any)

	defaultStateDir string
	stateErr        error
	cfgErr          string

	cancel      context.CancelFunc
	loopDone    chan struct{}
	loopRunning bool
	triggerCh   chan struct{}
	lastTick    time.Time
	evaluated   map[string]string

	gatesMu sync.Mutex
	gates   map[string]chan struct{}
}

// NewEngine builds an engine with the given credential source and providers.
func NewEngine(source CredentialSource, providers []Provider, opts Options) (*Engine, error) {
	client := opts.HTTPClient
	if client == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = http.ProxyFromEnvironment
		client = &http.Client{Timeout: 30 * time.Second, Transport: transport}
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	logf := opts.Logger
	if logf == nil {
		logf = func(string, string, ...any) {}
	}
	stateDir := strings.TrimSpace(opts.DefaultStateDir)
	if stateDir == "" {
		base, err := os.UserConfigDir()
		if err != nil || strings.TrimSpace(base) == "" {
			base = os.TempDir()
		}
		stateDir = filepath.Join(base, "omc-workbuddy-oauth")
	}
	store, err := NewStore(stateDir)
	if err != nil {
		return nil, err
	}
	e := &Engine{
		providers:       map[string]*engineProvider{},
		source:          source,
		store:           store,
		loc:             mustLocation(defaultTimezone),
		httpClient:      client,
		now:             nowFn,
		logf:            logf,
		defaultStateDir: stateDir,
		triggerCh:       make(chan struct{}, 1),
		evaluated:       map[string]string{},
		gates:           map[string]chan struct{}{},
	}
	for _, provider := range providers {
		if provider == nil {
			continue
		}
		id := strings.TrimSpace(provider.ID())
		if id == "" {
			return nil, errors.New("automation provider has an empty id")
		}
		if _, exists := e.providers[id]; exists {
			return nil, fmt.Errorf("duplicate automation provider %q", id)
		}
		ep := &engineProvider{provider: provider, jobs: map[string]JobSpec{}}
		for _, job := range provider.Jobs() {
			jobID := strings.TrimSpace(job.ID)
			if jobID == "" {
				return nil, fmt.Errorf("automation provider %q has a job with an empty id", id)
			}
			if _, exists := ep.jobs[jobID]; exists {
				return nil, fmt.Errorf("automation provider %q has duplicate job %q", id, jobID)
			}
			job.ID = jobID
			ep.jobs[jobID] = job
			ep.order = append(ep.order, jobID)
		}
		e.providers[id] = ep
		e.providerOrder = append(e.providerOrder, id)
	}
	return e, nil
}

func mustLocation(name string) *time.Location {
	loc, err := loadLocation(name)
	if err != nil {
		return time.FixedZone("CST", 8*60*60)
	}
	return loc
}

// Configure validates and applies engine configuration, restarting the
// scheduler loop when needed.
func (e *Engine) Configure(cfg Config) error {
	if cfg.AccountDelay < 0 {
		return errors.New("invalid automation account_delay: must not be negative")
	}
	if cfg.AccountDelay > time.Minute {
		return errors.New("invalid automation account_delay: must be at most 1m")
	}
	loc, err := loadLocation(cfg.Timezone)
	if err != nil {
		return err
	}
	cfg.Timezone = strings.TrimSpace(cfg.Timezone)
	if cfg.Timezone == "" {
		cfg.Timezone = defaultTimezone
	}

	e.mu.Lock()
	// Validate every configured schedule before mutating state.
	for id, ep := range e.providers {
		pcfg := cfg.Providers[id]
		for _, jobID := range ep.order {
			jcfg := pcfg.Jobs[jobID]
			if _, err := compileSchedule(ep.jobs[jobID], jcfg); err != nil {
				e.mu.Unlock()
				return fmt.Errorf("invalid automation schedule for %s/%s: %w", id, jobID, err)
			}
		}
	}
	stateDir := strings.TrimSpace(cfg.StateDir)
	if stateDir == "" {
		stateDir = e.defaultStateDir
	}
	if stateDir != "" {
		if err := e.store.SetDir(stateDir); err != nil {
			e.stateErr = err
			e.mu.Unlock()
			return fmt.Errorf("invalid automation state_dir: %w", err)
		}
		e.stateErr = nil
	}

	e.cfg = cloneConfig(cfg)
	e.loc = loc
	e.cfgErr = ""
	e.evaluated = map[string]string{}
	oldCancel, oldDone := e.cancel, e.loopDone
	e.loopRunning = false
	e.cancel = nil
	e.loopDone = nil
	start := cfg.Enabled && e.source != nil
	var newCtx context.Context
	var newCancel context.CancelFunc
	var newDone chan struct{}
	if start {
		newCtx, newCancel = context.WithCancel(context.Background())
		newDone = make(chan struct{})
		e.loopRunning = true
		e.cancel = newCancel
		e.loopDone = newDone
	}
	e.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
		if oldDone != nil {
			<-oldDone
		}
	}
	if start {
		go e.loop(newCtx, newDone)
	}
	return nil
}

func cloneConfig(cfg Config) Config {
	out := cfg
	out.Providers = make(map[string]ProviderConfig, len(cfg.Providers))
	for id, pcfg := range cfg.Providers {
		cp := ProviderConfig{Enabled: pcfg.Enabled}
		if len(pcfg.Jobs) > 0 {
			cp.Jobs = make(map[string]JobConfig, len(pcfg.Jobs))
			for jobID, jcfg := range pcfg.Jobs {
				jcopy := JobConfig{Enabled: jcfg.Enabled, Interval: jcfg.Interval}
				if len(jcfg.At) > 0 {
					jcopy.At = append([]string(nil), jcfg.At...)
				}
				cp.Jobs[jobID] = jcopy
			}
		}
		out.Providers[id] = cp
	}
	return out
}

// SetStateDir moves run state into dir when no explicit state_dir is
// configured. It is called when the host first reports its auth directory.
func (e *Engine) SetStateDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	clean, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.defaultStateDir = clean
	if strings.TrimSpace(e.cfg.StateDir) != "" {
		return nil
	}
	if e.store == nil {
		return nil
	}
	if err := e.store.SetDir(clean); err != nil {
		e.stateErr = err
		return err
	}
	e.stateErr = nil
	return nil
}

// Stop cancels the scheduler loop and waits for it to exit.
func (e *Engine) Stop(ctx context.Context) error {
	e.mu.Lock()
	cancel, done := e.cancel, e.loopDone
	e.loopRunning = false
	e.cancel = nil
	e.loopDone = nil
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Trigger wakes the scheduler loop without waiting for the next tick.
func (e *Engine) Trigger() {
	select {
	case e.triggerCh <- struct{}{}:
	default:
	}
}

// Store exposes the persistent run store for diagnostics and tests.
func (e *Engine) Store() *Store {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.store
}

func (e *Engine) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.triggerCh:
		case <-timer.C:
		}
		if ctx.Err() != nil {
			return
		}
		e.runDue(ctx)
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(loopInterval)
	}
}

func (e *Engine) gateFor(key string) chan struct{} {
	e.gatesMu.Lock()
	defer e.gatesMu.Unlock()
	gate := e.gates[key]
	if gate == nil {
		gate = make(chan struct{}, 1)
		e.gates[key] = gate
	}
	return gate
}

func acquireGate(ctx context.Context, gate chan struct{}) bool {
	select {
	case gate <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func releaseGate(gate chan struct{}) {
	select {
	case <-gate:
	default:
	}
}

func (e *Engine) runDue(ctx context.Context) {
	e.mu.Lock()
	if !e.cfg.Enabled || e.source == nil {
		e.mu.Unlock()
		return
	}
	now := e.now()
	loc, cfg, source, store := e.loc, cloneConfig(e.cfg), e.source, e.store
	providers := make([]*engineProvider, 0, len(e.providerOrder))
	for _, id := range e.providerOrder {
		providers = append(providers, e.providers[id])
	}
	e.lastTick = now
	e.mu.Unlock()

	type jobRuntime struct {
		spec       JobSpec
		sched      scheduleSpec
		cfg        JobConfig
		active     bool
		latestSlot string
	}
	plans := make(map[string]map[string]jobRuntime, len(providers))
	potential := false
	for _, ep := range providers {
		pcfg := cfg.Providers[ep.provider.ID()]
		if pcfg.Enabled != nil && !*pcfg.Enabled {
			continue
		}
		jobs := map[string]jobRuntime{}
		for _, jobID := range ep.order {
			jcfg := pcfg.Jobs[jobID]
			spec := ep.jobs[jobID]
			sched, err := compileSchedule(spec, jcfg)
			if err != nil {
				continue
			}
			active := !(jcfg.Enabled != nil && !*jcfg.Enabled)
			rt := jobRuntime{spec: spec, sched: sched, cfg: jcfg, active: active}
			if active {
				latestSlot, couldRun := e.jobCouldRunNow(ep.provider.ID(), spec, sched, now, loc, cfg.RunOnStart, store)
				rt.latestSlot = latestSlot
				if couldRun {
					potential = true
				}
			}
			jobs[jobID] = rt
		}
		plans[ep.provider.ID()] = jobs
	}
	if !potential {
		return
	}
	creds, err := source.List(ctx)
	if err != nil {
		e.mu.Lock()
		e.cfgErr = "list credentials: " + err.Error()
		e.mu.Unlock()
		e.logf("warn", "automation: list credentials failed: %v", err)
		return
	}

	type accountPlan struct {
		ep   *engineProvider
		cred Credential
	}
	accounts := make([]accountPlan, 0, len(creds))
	for _, ep := range providers {
		jobs := plans[ep.provider.ID()]
		if len(jobs) == 0 {
			continue
		}
		types := typeSet(ep.provider.CredentialTypes())
		for _, rawCred := range creds {
			cred := normalizeCredential(rawCred, ep.provider.ID())
			if !credentialMatchesType(cred, types) || cred.Disabled {
				continue
			}
			accounts = append(accounts, accountPlan{ep: ep, cred: cred})
		}
	}

	firstAccount := true
	for _, acct := range accounts {
		if ctx.Err() != nil {
			return
		}
		type dueJob struct {
			rt       jobRuntime
			decision slotDecision
		}
		due := make([]dueJob, 0, 3)
		for _, jobID := range acct.ep.order {
			rt, ok := plans[acct.ep.provider.ID()][jobID]
			if !ok || !rt.active {
				continue
			}
			rec, hasRec := store.Get(acct.cred.Key(), jobID)
			decision := decideDue(rt.sched, rec, hasRec, now, loc, cfg.RunOnStart)
			if decision.Due {
				due = append(due, dueJob{rt: rt, decision: decision})
			}
		}
		if len(due) == 0 {
			continue
		}
		if !firstAccount && cfg.AccountDelay > 0 {
			if !sleepCtx(ctx, cfg.AccountDelay) {
				return
			}
		}
		firstAccount = false
		for _, item := range due {
			if ctx.Err() != nil {
				return
			}
			out := e.execute(ctx, acct.ep.provider, item.rt.spec, item.rt.sched, acct.cred, item.decision, cfg, loc, store)
			e.logf("info", "automation: %s/%s %s -> %s: %s", out.Provider, out.Job, displayAccount(out.Account), out.Status, out.Summary)
		}
	}
	// Record that this tick's slot was evaluated so idle ticks do not keep
	// listing credentials every 20 seconds. Retries are still detected from
	// persisted NextRetryAt independently of this marker.
	e.mu.Lock()
	for providerID, jobs := range plans {
		for jobID, rt := range jobs {
			if rt.active && rt.latestSlot != "" {
				e.evaluated[providerID+"|"+jobID] = rt.latestSlot
			}
		}
	}
	e.mu.Unlock()
}

func (e *Engine) jobCouldRunNow(providerID string, spec JobSpec, sched scheduleSpec, now time.Time, loc *time.Location, runOnStart bool, store *Store) (string, bool) {
	if sched.interval > 0 {
		hasAny := false
		for _, rec := range store.All() {
			if rec.Provider != providerID || rec.Job != spec.ID {
				continue
			}
			hasAny = true
			if d := decideDue(sched, rec, true, now, loc, runOnStart); d.Due {
				return "", true
			}
		}
		return "", !hasAny
	}
	today := slotsForDay(now, loc, sched.times)
	var latest *daySlot
	for i := range today {
		if !today[i].at.After(now) {
			latest = &today[i]
		}
	}
	latestKey := ""
	if latest != nil {
		latestKey = latest.key
	}
	for _, rec := range store.All() {
		if rec.Provider != providerID || rec.Job != spec.ID {
			continue
		}
		if (rec.Status == StatusFailed || rec.Status == StatusPartial) && rec.Attempts < sched.maxAttempts &&
			!rec.NextRetryAt.IsZero() && !now.Before(rec.NextRetryAt) {
			return latestKey, true
		}
	}
	if latest == nil {
		return "", false
	}
	if now.Sub(latest.at) > liveSlotGrace && !runOnStart {
		return latestKey, false
	}
	e.mu.Lock()
	evaluated := e.evaluated[providerID+"|"+spec.ID]
	e.mu.Unlock()
	if evaluated == latestKey {
		return latestKey, false
	}
	return latestKey, true
}

func (e *Engine) execute(ctx context.Context, provider Provider, spec JobSpec, sched scheduleSpec, cred Credential, decision slotDecision, cfg Config, loc *time.Location, store *Store) Outcome {
	now := e.now()
	started := now.UTC()
	out := Outcome{
		Provider:  provider.ID(),
		Job:       spec.ID,
		Account:   cred.Ref(),
		StartedAt: started,
		Attempts:  decision.Attempts + 1,
	}
	gate := e.gateFor(cred.Key())
	if !acquireGate(ctx, gate) {
		out.Status = StatusFailed
		out.Summary = "canceled before start"
		out.Error = ctx.Err().Error()
		out.FinishedAt = e.now().UTC()
		return out
	}
	defer releaseGate(gate)

	runCred := cred
	if loader, ok := e.source.(CredentialLoader); ok {
		if fresh, err := loader.Load(ctx, cred); err != nil {
			out.Status = StatusFailed
			out.Summary = "load credential: " + err.Error()
			out.Error = err.Error()
			out.FinishedAt = e.now().UTC()
			e.persist(store, cred, spec, sched, decision, out, cfg, loc)
			return out
		} else {
			fresh.Provider = firstNonEmpty(fresh.Provider, cred.Provider)
			fresh.AuthID = firstNonEmpty(fresh.AuthID, cred.AuthID)
			fresh.AuthIndex = firstNonEmpty(fresh.AuthIndex, cred.AuthIndex)
			fresh.Name = firstNonEmpty(fresh.Name, cred.Name)
			fresh.Label = firstNonEmpty(fresh.Label, cred.Label)
			fresh.Type = firstNonEmpty(fresh.Type, cred.Type)
			fresh.Disabled = cred.Disabled
			runCred = fresh
		}
	}
	out.Account = runCred.Ref()

	reload := func(reloadCtx context.Context) (Credential, error) {
		if loader, ok := e.source.(CredentialLoader); ok {
			fresh, err := loader.Load(reloadCtx, runCred)
			if err != nil {
				return Credential{}, err
			}
			fresh.Provider = firstNonEmpty(fresh.Provider, runCred.Provider)
			fresh.AuthID = firstNonEmpty(fresh.AuthID, runCred.AuthID)
			fresh.AuthIndex = firstNonEmpty(fresh.AuthIndex, runCred.AuthIndex)
			fresh.Name = firstNonEmpty(fresh.Name, runCred.Name)
			fresh.Label = firstNonEmpty(fresh.Label, runCred.Label)
			fresh.Type = firstNonEmpty(fresh.Type, runCred.Type)
			runCred = fresh
			return fresh, nil
		}
		return runCred, nil
	}
	save := func(saveCtx context.Context, raw []byte) error {
		if err := e.source.Save(saveCtx, runCred, raw); err != nil {
			return err
		}
		runCred.Raw = append([]byte(nil), raw...)
		return nil
	}
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = defaultJobTimeout
	}
	jobCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	env := &Env{
		Credential: runCred,
		Now:        now,
		Location:   loc,
		HTTP:       e.httpClient,
		Reload:     reload,
		Save:       save,
		Logf: func(level, format string, args ...any) {
			e.logf(level, "automation %s/%s %s: "+format, append([]any{provider.ID(), spec.ID, displayAccount(runCred.Ref())}, args...)...)
		},
	}
	var result Result
	var runErr error
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				runErr = fmt.Errorf("provider panic: %v", recovered)
			}
		}()
		result, runErr = provider.Run(jobCtx, spec, env)
	}()
	finished := e.now().UTC()
	out.FinishedAt = finished
	if runErr != nil {
		out.Status = StatusFailed
		out.Summary = runErr.Error()
		out.Error = runErr.Error()
	} else {
		result = result.Normalized()
		out.Status = result.Status
		out.Summary = result.Summary
		out.Credits = result.Credits
		out.Details = result.Details
	}
	e.persist(store, runCred, spec, sched, decision, out, cfg, loc)
	return out
}

func (e *Engine) persist(store *Store, cred Credential, spec JobSpec, sched scheduleSpec, decision slotDecision, out Outcome, cfg Config, loc *time.Location) {
	now := e.now().UTC()
	slotDay := decision.SlotDay
	if slotDay == "" {
		slotDay = dayKey(now, loc)
	}
	slot := decision.Slot
	if slot == "" {
		slot = slotDay + "T" + now.In(loc).Format("15:04")
	}
	attempts := decision.Attempts + 1
	successDay := ""
	if out.Status == StatusOK || out.Status == StatusSkipped {
		successDay = slotDay
	}
	nextRetry := time.Time{}
	if decision.Reason != "manual" && (out.Status == StatusFailed || out.Status == StatusPartial) && attempts < sched.maxAttempts {
		nextRetry = now.Add(sched.retryDelay(attempts))
	}
	var details json.RawMessage
	if out.Details != nil {
		if raw, err := json.Marshal(out.Details); err == nil {
			details = raw
		}
	}
	successDayKeep := ""
	if prev, ok := store.Get(cred.Key(), out.Job); ok && prev.SuccessDay == slotDay {
		successDayKeep = prev.SuccessDay
	}
	if successDay == "" {
		successDay = successDayKeep
	}
	rec := RunRecord{
		Provider:    out.Provider,
		AuthID:      cred.AuthID,
		AuthIndex:   cred.AuthIndex,
		Account:     displayAccount(cred.Ref()),
		Type:        cred.Type,
		Job:         out.Job,
		SlotDay:     slotDay,
		Slot:        slot,
		SuccessDay:  successDay,
		Status:      out.Status,
		Summary:     out.Summary,
		Credits:     out.Credits,
		Details:     details,
		Attempts:    attempts,
		StartedAt:   out.StartedAt,
		FinishedAt:  out.FinishedAt,
		NextRetryAt: nextRetry,
		Error:       out.Error,
	}
	if err := store.Put(cred.Key(), rec); err != nil {
		e.logf("warn", "automation: persist state failed: %v", err)
	}
}

// RunNow executes matching jobs immediately. Scheduled runs and manual runs
// share the per-account gate, so a credential is never mutated concurrently.
func (e *Engine) RunNow(ctx context.Context, filter RunFilter) ([]Outcome, error) {
	e.mu.Lock()
	source := e.source
	loc := e.loc
	cfg := cloneConfig(e.cfg)
	store := e.store
	providers := make([]*engineProvider, 0, len(e.providerOrder))
	for _, id := range e.providerOrder {
		providers = append(providers, e.providers[id])
	}
	e.mu.Unlock()
	if source == nil {
		return nil, errors.New("automation credential source unavailable")
	}
	providerFilter := strings.ToLower(strings.TrimSpace(filter.Provider))
	jobFilter := strings.ToLower(strings.TrimSpace(filter.Job))
	accountFilter := strings.ToLower(strings.TrimSpace(filter.Account))

	foundProvider := providerFilter == ""
	foundJob := jobFilter == ""
	var outcomes []Outcome
	firstAccount := true
	for _, ep := range providers {
		providerID := ep.provider.ID()
		if providerFilter != "" && strings.ToLower(providerID) != providerFilter {
			continue
		}
		foundProvider = true
		pcfg := cfg.Providers[providerID]
		if filter.Provider == "" && !(pcfg.Enabled == nil || *pcfg.Enabled) {
			continue
		}
		selectedJobs := make([]struct {
			spec  JobSpec
			sched scheduleSpec
		}, 0, len(ep.order))
		for _, jobID := range ep.order {
			if jobFilter != "" && strings.ToLower(jobID) != jobFilter {
				continue
			}
			foundJob = true
			jcfg := pcfg.Jobs[jobID]
			enabled := !(jcfg.Enabled != nil && !*jcfg.Enabled)
			if jobFilter == "" && !enabled {
				continue
			}
			sched, err := compileSchedule(ep.jobs[jobID], jcfg)
			if err != nil {
				return outcomes, err
			}
			selectedJobs = append(selectedJobs, struct {
				spec  JobSpec
				sched scheduleSpec
			}{ep.jobs[jobID], sched})
		}
		if len(selectedJobs) == 0 {
			continue
		}
		creds, err := source.List(ctx)
		if err != nil {
			return outcomes, fmt.Errorf("list credentials: %w", err)
		}
		types := typeSet(ep.provider.CredentialTypes())
		for _, rawCred := range creds {
			if ctx.Err() != nil {
				return outcomes, ctx.Err()
			}
			cred := normalizeCredential(rawCred, providerID)
			if !credentialMatchesType(cred, types) {
				continue
			}
			if accountFilter != "" && !accountMatches(cred, accountFilter) {
				continue
			}
			if cred.Disabled && !filter.IncludeDisabled && accountFilter == "" {
				continue
			}
			if !firstAccount && cfg.AccountDelay > 0 {
				if !sleepCtx(ctx, cfg.AccountDelay) {
					return outcomes, ctx.Err()
				}
			}
			firstAccount = false
			for _, item := range selectedJobs {
				if ctx.Err() != nil {
					return outcomes, ctx.Err()
				}
				now := e.now()
				attemptsToday := 0
				if rec, ok := store.Get(cred.Key(), item.spec.ID); ok && rec.SlotDay == dayKey(now, loc) {
					attemptsToday = rec.Attempts
				}
				decision := slotDecision{
					Due:      true,
					Reason:   "manual",
					SlotDay:  dayKey(now, loc),
					Slot:     dayKey(now, loc) + "T" + now.In(loc).Format("15:04"),
					Attempts: attemptsToday,
				}
				out := e.execute(ctx, ep.provider, item.spec, item.sched, cred, decision, cfg, loc, store)
				outcomes = append(outcomes, out)
			}
		}
	}
	if !foundProvider {
		return nil, fmt.Errorf("unknown automation provider %q", filter.Provider)
	}
	if !foundJob {
		return nil, fmt.Errorf("unknown automation job %q", filter.Job)
	}
	return outcomes, nil
}

func accountMatches(cred Credential, filter string) bool {
	for _, value := range []string{cred.Label, cred.AuthID, cred.AuthIndex, cred.Name, cred.Key()} {
		v := strings.ToLower(strings.TrimSpace(value))
		if v == "" {
			continue
		}
		if v == filter || strings.Contains(v, filter) {
			return true
		}
	}
	return false
}

func normalizeCredential(cred Credential, providerID string) Credential {
	if strings.TrimSpace(cred.Provider) == "" {
		cred.Provider = providerID
	}
	if strings.TrimSpace(cred.Type) == "" {
		cred.Type = cred.Provider
	}
	return cred
}

func typeSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, v := range values {
		if v = strings.ToLower(strings.TrimSpace(v)); v != "" {
			out[v] = true
		}
	}
	return out
}

func credentialMatchesType(cred Credential, types map[string]bool) bool {
	if len(types) == 0 {
		return true
	}
	return types[strings.ToLower(strings.TrimSpace(cred.Type))] || types[strings.ToLower(strings.TrimSpace(cred.Provider))]
}

func displayAccount(ref AccountRef) string {
	for _, value := range []string{ref.Label, ref.Name, ref.AuthID, ref.AuthIndex} {
		if v := strings.TrimSpace(value); v != "" {
			return v
		}
	}
	return "account"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
