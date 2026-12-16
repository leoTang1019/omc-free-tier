package automation

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

const (
	defaultTimezone = "Asia/Shanghai"
	// liveSlotGrace is how late a normal ticker may fire for a slot when
	// RunOnStart is off. A process that was down for longer than this skips the
	// missed slot instead of running it at an arbitrary time.
	liveSlotGrace = 2 * time.Minute
)

var defaultRetryBackoff = []time.Duration{15 * time.Minute, time.Hour, 4 * time.Hour}

type clockTime struct {
	hour   int
	minute int
	label  string
}

type scheduleSpec struct {
	times       []clockTime
	interval    time.Duration
	oncePerDay  bool
	maxAttempts int
	backoff     []time.Duration
}

type slotDecision struct {
	Due      bool
	Reason   string
	SlotDay  string
	Slot     string
	Attempts int
}

func loadLocation(name string) (*time.Location, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = defaultTimezone
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("invalid automation timezone %q", name)
	}
	return loc, nil
}

func parseClock(raw string) (clockTime, error) {
	s := strings.TrimSpace(raw)
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return clockTime{}, fmt.Errorf("invalid automation time %q (want HH:MM)", raw)
	}
	h, errH := strconv.Atoi(parts[0])
	m, errM := strconv.Atoi(parts[1])
	if errH != nil || errM != nil || len(parts[1]) != 2 || h < 0 || h > 23 || m < 0 || m > 59 {
		return clockTime{}, fmt.Errorf("invalid automation time %q (want HH:MM)", raw)
	}
	return clockTime{hour: h, minute: m, label: fmt.Sprintf("%02d:%02d", h, m)}, nil
}

func parseTimes(values []string) ([]clockTime, error) {
	seen := map[string]bool{}
	out := make([]clockTime, 0, len(values))
	for _, value := range values {
		for _, raw := range strings.Split(value, ",") {
			if strings.TrimSpace(raw) == "" {
				continue
			}
			ct, err := parseClock(raw)
			if err != nil {
				return nil, err
			}
			if seen[ct.label] {
				continue
			}
			seen[ct.label] = true
			out = append(out, ct)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].hour != out[j].hour {
			return out[i].hour < out[j].hour
		}
		return out[i].minute < out[j].minute
	})
	return out, nil
}

func compileSchedule(spec JobSpec, cfg JobConfig) (scheduleSpec, error) {
	var s scheduleSpec
	s.oncePerDay = spec.OncePerDay
	s.maxAttempts = spec.MaxAttempts
	if s.maxAttempts <= 0 {
		s.maxAttempts = 1
	}
	s.backoff = append([]time.Duration(nil), spec.RetryBackoff...)
	if len(s.backoff) == 0 {
		s.backoff = append([]time.Duration(nil), defaultRetryBackoff...)
	}
	if cfg.Interval > 0 {
		s.interval = cfg.Interval
		return s, nil
	}
	if spec.DefaultInterval > 0 && len(cfg.At) == 0 {
		s.interval = spec.DefaultInterval
		return s, nil
	}
	times := cfg.At
	if len(times) == 0 {
		times = spec.DefaultAt
	}
	parsed, err := parseTimes(times)
	if err != nil {
		return s, err
	}
	if len(parsed) == 0 {
		return s, fmt.Errorf("automation job %q has no schedule time", spec.ID)
	}
	s.times = parsed
	return s, nil
}

func (s scheduleSpec) label() string {
	if s.interval > 0 {
		return "every " + s.interval.String()
	}
	labels := make([]string, 0, len(s.times))
	for _, t := range s.times {
		labels = append(labels, t.label)
	}
	return strings.Join(labels, ",")
}

func (s scheduleSpec) retryDelay(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	idx := attempts - 1
	if idx >= len(s.backoff) {
		idx = len(s.backoff) - 1
	}
	if idx < 0 {
		return 15 * time.Minute
	}
	return s.backoff[idx]
}

func dayKey(t time.Time, loc *time.Location) string {
	return t.In(loc).Format("2006-01-02")
}

type daySlot struct {
	at   time.Time
	key  string
	hour int
	min  int
}

func slotsForDay(day time.Time, loc *time.Location, times []clockTime) []daySlot {
	y, m, d := day.In(loc).Date()
	out := make([]daySlot, 0, len(times))
	for _, tm := range times {
		at := time.Date(y, m, d, tm.hour, tm.minute, 0, 0, loc)
		out = append(out, daySlot{
			at:   at,
			key:  dayKey(at, loc) + "T" + tm.label,
			hour: tm.hour,
			min:  tm.minute,
		})
	}
	return out
}

// decideDue answers whether an account and job should run at now. It is pure
// so it can be tested without starting the scheduler loop.
func decideDue(sched scheduleSpec, rec RunRecord, hasRec bool, now time.Time, loc *time.Location, runOnStart bool) slotDecision {
	if sched.interval > 0 {
		day := dayKey(now, loc)
		attempts := 0
		if hasRec && rec.SlotDay == day {
			attempts = rec.Attempts
		}
		if hasRec {
			next := rec.FinishedAt.Add(sched.interval)
			if rec.FinishedAt.IsZero() {
				next = now
			}
			if rec.Status == StatusFailed || rec.Status == StatusPartial {
				if rec.NextRetryAt.IsZero() || !now.Before(rec.NextRetryAt) {
					next = now
				} else {
					next = rec.NextRetryAt
				}
				if rec.Attempts >= sched.maxAttempts {
					next = rec.FinishedAt.Add(sched.interval)
				}
			}
			if now.Before(next) {
				return slotDecision{}
			}
			reason := "interval"
			if rec.Status == StatusFailed || rec.Status == StatusPartial {
				reason = "retry"
			}
			return slotDecision{Due: true, Reason: reason, SlotDay: day, Slot: dayKey(now, loc) + "T" + now.In(loc).Format("15:04"), Attempts: attempts}
		}
		return slotDecision{Due: true, Reason: "interval", SlotDay: day, Slot: dayKey(now, loc) + "T" + now.In(loc).Format("15:04")}
	}

	day := dayKey(now, loc)
	today := slotsForDay(now, loc, sched.times)
	passed := make([]daySlot, 0, len(today))
	for _, slot := range today {
		if !slot.at.After(now) {
			passed = append(passed, slot)
		}
	}
	if len(passed) == 0 {
		return slotDecision{}
	}
	if hasRec && rec.SuccessDay == day && sched.oncePerDay {
		return slotDecision{}
	}

	attemptsToday := 0
	if hasRec && rec.SlotDay == day {
		attemptsToday = rec.Attempts
	}
	if hasRec && rec.SlotDay == day && (rec.Status == StatusFailed || rec.Status == StatusPartial) &&
		rec.Attempts < sched.maxAttempts && !rec.NextRetryAt.IsZero() && !now.Before(rec.NextRetryAt) {
		return slotDecision{
			Due:      true,
			Reason:   "retry",
			SlotDay:  rec.SlotDay,
			Slot:     rec.Slot,
			Attempts: attemptsToday,
		}
	}

	latest := passed[len(passed)-1]
	if hasRec && rec.SlotDay == day && rec.Slot == latest.key {
		return slotDecision{}
	}
	late := now.Sub(latest.at)
	if late > liveSlotGrace && !runOnStart {
		return slotDecision{}
	}
	return slotDecision{
		Due:      true,
		Reason:   "slot",
		SlotDay:  day,
		Slot:     latest.key,
		Attempts: attemptsToday,
	}
}

// nextRunAfter computes the next planned slot for status display.
func nextRunAfter(sched scheduleSpec, now time.Time, loc *time.Location) time.Time {
	if sched.interval > 0 {
		return now.Add(sched.interval)
	}
	base := now.In(loc)
	for offset := 0; offset <= 2; offset++ {
		day := base.AddDate(0, 0, offset)
		for _, slot := range slotsForDay(day, loc, sched.times) {
			if slot.at.After(now) {
				return slot.at
			}
		}
	}
	return time.Time{}
}

// nextAccountRun returns the earliest future time an account will run,
// accounting for a completed day and a pending retry.
func nextAccountRun(sched scheduleSpec, rec RunRecord, hasRec bool, now time.Time, loc *time.Location) time.Time {
	if sched.interval > 0 {
		if !hasRec {
			return now
		}
		next := rec.FinishedAt.Add(sched.interval)
		if rec.Status == StatusFailed || rec.Status == StatusPartial {
			if rec.Attempts < sched.maxAttempts && !rec.NextRetryAt.IsZero() && rec.NextRetryAt.Before(next) {
				return rec.NextRetryAt
			}
		}
		if next.Before(now) {
			return now
		}
		return next
	}
	if hasRec && (rec.Status == StatusFailed || rec.Status == StatusPartial) {
		if rec.Attempts < sched.maxAttempts && rec.NextRetryAt.After(now) {
			return rec.NextRetryAt
		}
	}
	if sched.oncePerDay && hasRec && rec.SuccessDay == dayKey(now, loc) {
		// The next run is the first slot of the next day.
		return nextRunAfter(sched, now, loc)
	}
	if d := decideDue(sched, rec, hasRec, now, loc, true); d.Due {
		return now
	}
	next := nextRunAfter(sched, now, loc)
	return next
}
