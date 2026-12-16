package automation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeSource struct {
	mu      sync.Mutex
	creds   []Credential
	raws    map[string][]byte
	saved   int
	listErr error
}

func newFakeSource(creds ...Credential) *fakeSource {
	f := &fakeSource{raws: map[string][]byte{}}
	for _, cred := range creds {
		if len(cred.Raw) > 0 {
			f.raws[cred.Key()] = append([]byte(nil), cred.Raw...)
		}
		f.creds = append(f.creds, cred)
	}
	return f
}

func (f *fakeSource) List(ctx context.Context) ([]Credential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := make([]Credential, 0, len(f.creds))
	for _, cred := range f.creds {
		if raw, ok := f.raws[cred.Key()]; ok {
			cred.Raw = append([]byte(nil), raw...)
		}
		out = append(out, cred)
	}
	return out, nil
}

func (f *fakeSource) Load(ctx context.Context, cred Credential) (Credential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if raw, ok := f.raws[cred.Key()]; ok {
		cred.Raw = append([]byte(nil), raw...)
	}
	return cred, nil
}

func (f *fakeSource) Save(ctx context.Context, cred Credential, raw []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saved++
	f.raws[cred.Key()] = append([]byte(nil), raw...)
	return nil
}

type fakeCall struct {
	job     string
	account string
}

type fakeProvider struct {
	id    string
	types []string
	jobs  []JobSpec
	mu    sync.Mutex
	calls []fakeCall
	run   func(context.Context, JobSpec, *Env) (Result, error)
	gate  chan struct{}
}

func (f *fakeProvider) ID() string                { return f.id }
func (f *fakeProvider) Name() string              { return "Fake" }
func (f *fakeProvider) CredentialTypes() []string { return f.types }
func (f *fakeProvider) Jobs() []JobSpec           { return f.jobs }

func (f *fakeProvider) Run(ctx context.Context, job JobSpec, env *Env) (Result, error) {
	if f.gate != nil {
		select {
		case f.gate <- struct{}{}:
			defer func() { <-f.gate }()
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}
	f.mu.Lock()
	f.calls = append(f.calls, fakeCall{job: job.ID, account: env.Credential.Label})
	fn := f.run
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, job, env)
	}
	return Result{Status: StatusOK, Summary: "ok"}, nil
}

func (f *fakeProvider) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func testJob(spec JobSpec) JobSpec {
	if len(spec.DefaultAt) == 0 && spec.DefaultInterval == 0 {
		spec.DefaultAt = []string{"08:40"}
	}
	if spec.Timeout == 0 {
		spec.Timeout = 5 * time.Second
	}
	return spec
}

func TestScheduleDecisionAndRetries(t *testing.T) {
	loc, err := loadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	sched, err := compileSchedule(testJob(JobSpec{ID: "checkin", OncePerDay: true, MaxAttempts: 3}), JobConfig{At: []string{"08:40,20:40"}})
	if err != nil {
		t.Fatal(err)
	}
	morning := time.Date(2026, 12, 16, 8, 40, 0, 0, loc)
	day := "2026-12-16"

	if d := decideDue(sched, RunRecord{}, false, morning.Add(-time.Minute), loc, false); d.Due {
		t.Fatalf("ran before slot: %+v", d)
	}
	d := decideDue(sched, RunRecord{}, false, morning, loc, false)
	if !d.Due || d.Slot != day+"T08:40" || d.Attempts != 0 {
		t.Fatalf("morning decision = %+v", d)
	}
	okRec := RunRecord{Status: StatusOK, SlotDay: day, Slot: day + "T08:40", SuccessDay: day, Attempts: 1}
	if d := decideDue(sched, okRec, true, morning.Add(10*time.Minute), loc, true); d.Due {
		t.Fatalf("reran after success: %+v", d)
	}
	if d := decideDue(sched, okRec, true, time.Date(2026, 12, 16, 20, 40, 0, 0, loc), loc, true); d.Due {
		t.Fatalf("once-per-day job reran in evening: %+v", d)
	}
	noOnce, _ := compileSchedule(testJob(JobSpec{ID: "x", OncePerDay: false, MaxAttempts: 1}), JobConfig{At: []string{"08:40,20:40"}})
	if d := decideDue(noOnce, okRec, true, time.Date(2026, 12, 16, 20, 40, 0, 0, loc), loc, true); !d.Due || d.Slot != day+"T20:40" {
		t.Fatalf("second slot decision = %+v", d)
	}

	failed := RunRecord{
		Status:      StatusFailed,
		SlotDay:     day,
		Slot:        day + "T08:40",
		Attempts:    1,
		NextRetryAt: morning.Add(15 * time.Minute),
	}
	if d := decideDue(sched, failed, true, morning.Add(5*time.Minute), loc, true); d.Due {
		t.Fatalf("retried before backoff: %+v", d)
	}
	if d := decideDue(sched, failed, true, morning.Add(15*time.Minute), loc, true); !d.Due || d.Reason != "retry" || d.Attempts != 1 {
		t.Fatalf("retry decision = %+v", d)
	}
	exhausted := failed
	exhausted.Attempts = 3
	exhausted.NextRetryAt = morning.Add(10 * time.Minute)
	if d := decideDue(sched, exhausted, true, morning.Add(20*time.Minute), loc, true); d.Due {
		t.Fatalf("exhausted retries still due: %+v", d)
	}
}

func TestScheduleRunOnStartCatchUp(t *testing.T) {
	loc, _ := loadLocation("Asia/Shanghai")
	sched, _ := compileSchedule(testJob(JobSpec{ID: "checkin"}), JobConfig{At: []string{"08:40"}})
	noon := time.Date(2026, 12, 16, 12, 0, 0, 0, loc)
	if d := decideDue(sched, RunRecord{}, false, noon, loc, false); d.Due {
		t.Fatalf("late start ran without catch-up: %+v", d)
	}
	if d := decideDue(sched, RunRecord{}, false, noon, loc, true); !d.Due {
		t.Fatalf("catch-up did not run: %+v", d)
	}
	if d := decideDue(sched, RunRecord{}, false, time.Date(2026, 12, 16, 8, 41, 30, 0, loc), loc, false); !d.Due {
		t.Fatalf("live slot within grace did not run: %+v", d)
	}
}

func TestEngineRunNowStateAndStatus(t *testing.T) {
	loc, _ := loadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, loc)
	dir := t.TempDir()
	source := newFakeSource(
		Credential{Provider: "fake", AuthID: "a1", Label: "Ada", Type: "fake", Raw: []byte("a1")},
		Credential{Provider: "fake", AuthID: "a2", Label: "Bob", Type: "fake", Disabled: true},
		Credential{Provider: "other", AuthID: "o1", Label: "Other", Type: "other"},
	)
	provider := &fakeProvider{
		id: "fake", types: []string{"fake"},
		jobs: []JobSpec{
			testJob(JobSpec{ID: "daily", Name: "Daily", OncePerDay: true, MaxAttempts: 3}),
			testJob(JobSpec{ID: "off", Name: "Off"}),
		},
	}
	engine, err := NewEngine(source, []Provider{provider}, Options{
		Now:             func() time.Time { return now },
		DefaultStateDir: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	off := false
	cfg := Config{
		Enabled: false, Timezone: "Asia/Shanghai", RunOnStart: true,
		Providers: map[string]ProviderConfig{
			"fake": {Jobs: map[string]JobConfig{"daily": {}, "off": {Enabled: &off}}},
		},
	}
	if err := engine.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	outcomes, err := engine.RunNow(context.Background(), RunFilter{Provider: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Account.Label != "Ada" || outcomes[0].Status != StatusOK {
		t.Fatalf("outcomes = %+v", outcomes)
	}
	if provider.callCount() != 1 {
		t.Fatalf("calls = %d, want 1 (disabled account/job skipped)", provider.callCount())
	}
	// An explicit job filter overrides the disabled flag for manual runs.
	outcomes, err = engine.RunNow(context.Background(), RunFilter{Provider: "fake", Job: "off", Account: "Bob", IncludeDisabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Job != "off" || outcomes[0].Account.Label != "Bob" {
		t.Fatalf("manual override outcomes = %+v", outcomes)
	}
	if _, err := engine.RunNow(context.Background(), RunFilter{Provider: "missing"}); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("unknown provider err = %v", err)
	}
	if _, err := engine.RunNow(context.Background(), RunFilter{Provider: "fake", Job: "missing"}); err == nil {
		t.Fatal("unknown job accepted")
	}
	rec, ok := engine.Store().Get("fake:a1", "daily")
	if !ok || rec.Status != StatusOK || rec.SuccessDay != "2026-12-16" || rec.Attempts != 1 {
		t.Fatalf("record = %+v ok=%v", rec, ok)
	}
	raw, err := os.ReadFile(filepath.Join(dir, stateFileName))
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(dir, stateFileName)); info.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode = %o", info.Mode().Perm())
	}
	if !strings.Contains(string(raw), `"fake:a1|daily"`) {
		t.Fatalf("state file missing record: %s", raw)
	}
	// Creating a new store over the same directory reloads state.
	reloaded, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := reloaded.Get("fake:a1", "daily"); !ok || got.Status != StatusOK {
		t.Fatalf("reloaded = %+v ok=%v", got, ok)
	}
	status := engine.Status(context.Background())
	if len(status.Providers) != 1 || len(status.Accounts) != 2 || len(status.LastRuns) != 2 {
		t.Fatalf("status = %+v", status)
	}
}

func TestEngineCatchUpDedupAndRetry(t *testing.T) {
	loc, _ := loadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 16, 8, 40, 0, 0, loc)
	dir := t.TempDir()
	source := newFakeSource(Credential{Provider: "fake", AuthID: "a1", Label: "Ada", Type: "fake", Raw: []byte("a1")})
	failFirst := true
	provider := &fakeProvider{
		id: "fake", types: []string{"fake"},
		jobs: []JobSpec{testJob(JobSpec{ID: "checkin", OncePerDay: true, MaxAttempts: 3, RetryBackoff: []time.Duration{15 * time.Minute}})},
		run: func(context.Context, JobSpec, *Env) (Result, error) {
			if failFirst {
				failFirst = false
				return Result{}, errors.New("temporary outage")
			}
			return Result{Status: StatusOK, Summary: "done"}, nil
		},
	}
	engine, err := NewEngine(source, []Provider{provider}, Options{
		Now:             func() time.Time { return now },
		DefaultStateDir: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Enabled: false, Timezone: "Asia/Shanghai", RunOnStart: true, Providers: map[string]ProviderConfig{"fake": {}}}
	if err := engine.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	// Drive the due evaluation directly with a controlled clock.
	engine.mu.Lock()
	engine.cfg.Enabled = true
	engine.mu.Unlock()
	engine.runDue(context.Background())
	if provider.callCount() != 1 {
		t.Fatalf("first due call count = %d", provider.callCount())
	}
	rec, _ := engine.Store().Get("fake:a1", "checkin")
	if rec.Status != StatusFailed || rec.Attempts != 1 || rec.NextRetryAt.IsZero() {
		t.Fatalf("failed record = %+v", rec)
	}
	now = now.Add(2 * time.Minute)
	engine.runDue(context.Background())
	if provider.callCount() != 1 {
		t.Fatalf("retried during backoff: %d", provider.callCount())
	}
	now = now.Add(14 * time.Minute)
	engine.runDue(context.Background())
	if provider.callCount() != 2 {
		t.Fatalf("retry did not run: %d", provider.callCount())
	}
	rec, _ = engine.Store().Get("fake:a1", "checkin")
	if rec.Status != StatusOK || rec.Attempts != 2 || rec.SuccessDay != "2026-12-16" {
		t.Fatalf("recovered record = %+v", rec)
	}
	now = now.Add(2 * time.Hour)
	engine.runDue(context.Background())
	if provider.callCount() != 2 {
		t.Fatalf("succeeded job reran: %d", provider.callCount())
	}
}

func TestEngineSerializesSameAccount(t *testing.T) {
	loc, _ := loadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, loc)
	dir := t.TempDir()
	source := newFakeSource(Credential{Provider: "fake", AuthID: "a1", Label: "Ada", Type: "fake", Raw: []byte("a1")})
	provider := &fakeProvider{
		id: "fake", types: []string{"fake"},
		jobs: []JobSpec{testJob(JobSpec{ID: "slow"})},
		gate: make(chan struct{}, 1),
		run: func(context.Context, JobSpec, *Env) (Result, error) {
			time.Sleep(20 * time.Millisecond)
			return Result{Status: StatusOK}, nil
		},
	}
	engine, err := NewEngine(source, []Provider{provider}, Options{Now: func() time.Time { return now }, DefaultStateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Configure(Config{Enabled: false, Timezone: "Asia/Shanghai"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := engine.RunNow(context.Background(), RunFilter{Provider: "fake", Job: "slow", Account: "Ada"})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if provider.callCount() != 2 {
		t.Fatalf("calls = %d", provider.callCount())
	}
}

func TestEngineRecoversProviderPanic(t *testing.T) {
	dir := t.TempDir()
	source := newFakeSource(Credential{Provider: "fake", AuthID: "a1", Label: "Ada", Type: "fake", Raw: []byte("a1")})
	provider := &fakeProvider{
		id: "fake", types: []string{"fake"}, jobs: []JobSpec{testJob(JobSpec{ID: "boom"})},
		run: func(context.Context, JobSpec, *Env) (Result, error) { panic("boom") },
	}
	engine, err := NewEngine(source, []Provider{provider}, Options{DefaultStateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Configure(Config{Enabled: false, Timezone: "Asia/Shanghai"}); err != nil {
		t.Fatal(err)
	}
	outcomes, err := engine.RunNow(context.Background(), RunFilter{Provider: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Status != StatusFailed || !strings.Contains(outcomes[0].Error, "panic") {
		t.Fatalf("panic outcome = %+v", outcomes)
	}
}

func TestEngineConfigValidation(t *testing.T) {
	dir := t.TempDir()
	provider := &fakeProvider{id: "fake", types: []string{"fake"}, jobs: []JobSpec{testJob(JobSpec{ID: "j"})}}
	engine, err := NewEngine(newFakeSource(), []Provider{provider}, Options{DefaultStateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []Config{
		{Timezone: "Mars/Olympus"},
		{Timezone: "Asia/Shanghai", AccountDelay: -time.Second},
		{Timezone: "Asia/Shanghai", AccountDelay: 2 * time.Minute},
		{Timezone: "Asia/Shanghai", Providers: map[string]ProviderConfig{"fake": {Jobs: map[string]JobConfig{"j": {At: []string{"25:00"}}}}}},
	} {
		if err := engine.Configure(cfg); err == nil {
			t.Fatalf("accepted invalid config: %+v", cfg)
		}
	}
}

func TestStoreMovesWithStateDir(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	store, err := NewStore(dirA)
	if err != nil {
		t.Fatal(err)
	}
	rec := RunRecord{Provider: "fake", AuthID: "a1", Job: "j", Status: StatusOK, FinishedAt: time.Now().UTC()}
	if err := store.Put("fake:a1", rec); err != nil {
		t.Fatal(err)
	}
	if err := store.SetDir(dirB); err != nil {
		t.Fatal(err)
	}
	if got, ok := store.Get("fake:a1", "j"); !ok || got.Status != StatusOK {
		t.Fatalf("after move = %+v ok=%v", got, ok)
	}
	if _, err := os.Stat(filepath.Join(dirB, stateFileName)); err != nil {
		t.Fatalf("state not written to new dir: %v", err)
	}
}
