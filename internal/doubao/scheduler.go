package doubao

import (
	"context"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const schedulerTick = 5 * time.Minute

// scheduler runs the daily check-in for every enabled account, each at its own randomly
// drawn time inside the configured window, executed serially.
type scheduler struct {
	plugin *Plugin
	mu     sync.Mutex
	// running guards against overlapping runs of the same account.
	running map[string]bool
}

func newScheduler(p *Plugin) *scheduler {
	return &scheduler{plugin: p, running: map[string]bool{}}
}

// start launches the background loop. It returns immediately; the loop stops when ctx is done.
func (s *scheduler) start(ctx context.Context) {
	ticker := time.NewTicker(schedulerTick)
	defer ticker.Stop()
	// Run one pass shortly after start so a freshly enabled account does not wait a full tick.
	s.runOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runOnce(ctx)
		}
	}
}

// runOnce evaluates every enabled account and checks in the ones whose planned time has come.
func (s *scheduler) runOnce(ctx context.Context) {
	cfg := s.plugin.Config()
	if !cfg.AutoCheckinEnabled {
		return
	}
	accounts, err := s.plugin.listCredentials()
	if err != nil {
		s.plugin.logf("warn", "doubao scheduler cannot list credentials", map[string]any{"error": err.Error()})
		return
	}
	now := time.Now()
	today := dayKey(now)
	// Shuffle the account order once per day so the execution order is not a fingerprint.
	order := make([]credential, 0, len(accounts))
	for _, cred := range accounts {
		if cred.Disabled || strings.TrimSpace(cred.Cookie) == "" {
			continue
		}
		order = append(order, cred)
	}
	rand.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })

	for _, cred := range order {
		if ctx.Err() != nil {
			return
		}
		st := s.plugin.state.ensure(cred.AccountID, cred.Label)
		if st.doneToday(today) {
			continue
		}
		planned, ok := s.planFor(cred.AccountID, today, cfg, now)
		if !ok {
			// The window for today has already passed; never backfill a missed day.
			continue
		}
		if now.Before(planned) {
			continue
		}
		s.checkinAccount(ctx, cred, cfg)
	}
}

// planFor returns today's execution time for an account, drawing it once per day and
// persisting it so restarts do not reshuffle. It reports false when today's window is over.
func (s *scheduler) planFor(accountID, today string, cfg PluginConfig, now time.Time) (time.Time, bool) {
	base, window, ok := parseWindow(cfg, now)
	if !ok {
		return time.Time{}, false
	}
	earliest := base.Add(-window)
	latest := base.Add(window)

	st := s.plugin.state.get(accountID)
	if st.PlannedDay == today && !st.PlannedAt.IsZero() {
		// Already drawn today. If it is still inside the window, honour it; if the process was
		// down past the window, do not backfill.
		if st.PlannedAt.After(latest) {
			return time.Time{}, false
		}
		return st.PlannedAt, true
	}

	// Draw inside the remaining window so a newly added account still runs today.
	from := earliest
	if now.After(from) {
		from = now
	}
	if from.After(latest) {
		return time.Time{}, false
	}
	span := latest.Sub(from)
	planned := from
	if span > 0 {
		planned = from.Add(time.Duration(rand.Int63n(int64(span) + 1)))
	}
	s.plugin.state.setPlan(accountID, planned, today)
	return planned, true
}

// parseWindow resolves the configured base time to today's instant plus the +/- spread.
func parseWindow(cfg PluginConfig, now time.Time) (base time.Time, window time.Duration, ok bool) {
	hh, mm, ok := parseHHMM(cfg.AutoCheckinTime)
	if !ok {
		hh, mm = 9, 0
	}
	hours := cfg.CheckinWindowHours
	if hours <= 0 {
		hours = 3
	}
	base = time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
	return base, time.Duration(hours) * time.Hour, true
}

func parseHHMM(value string) (int, int, bool) {
	parts := strings.Split(strings.TrimSpace(value), ":")
	if len(parts) != 2 {
		return 0, 0, false
	}
	hh, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	mm, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, 0, false
	}
	return hh, mm, true
}

// checkinAccount runs one account's check-in, guarded against concurrent execution.
func (s *scheduler) checkinAccount(ctx context.Context, cred credential, cfg PluginConfig) CheckinResult {
	s.mu.Lock()
	if s.running[cred.AccountID] {
		s.mu.Unlock()
		return CheckinResult{AccountID: cred.AccountID, Label: cred.Label, Outcome: OutcomeSkipped, Message: "正在签到中", At: time.Now(), Day: dayKey(time.Now())}
	}
	s.running[cred.AccountID] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.running, cred.AccountID)
		s.mu.Unlock()
	}()

	result := s.plugin.checkin(ctx, cred, cfg)
	rec := s.plugin.state.record(result)
	s.plugin.logf(logLevelFor(result), "doubao check-in finished", map[string]any{
		"account_id": result.AccountID,
		"label":      result.Label,
		"outcome":    string(result.Outcome),
		"message":    result.Message,
		"amount":     result.Amount,
		"streak":     rec.Streak,
	})
	return result
}

// checkinAllNow checks in every enabled account immediately, serially. Used by manual
// and batch actions from the panel.
func (s *scheduler) checkinAllNow(ctx context.Context, only []string) []CheckinResult {
	cfg := s.plugin.Config()
	accounts, err := s.plugin.listCredentials()
	if err != nil {
		return []CheckinResult{{Outcome: OutcomeFailed, Message: "读取凭证失败: " + err.Error(), At: time.Now(), Day: dayKey(time.Now())}}
	}
	want := map[string]bool{}
	for _, id := range only {
		want[id] = true
	}
	// Deterministic order for manual runs so the panel output is stable.
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].AccountID < accounts[j].AccountID })

	results := make([]CheckinResult, 0, len(accounts))
	for _, cred := range accounts {
		if len(want) > 0 && !want[cred.AccountID] {
			continue
		}
		if cred.Disabled {
			results = append(results, CheckinResult{AccountID: cred.AccountID, Label: cred.Label, Outcome: OutcomeSkipped, Message: "账号已停用", At: time.Now(), Day: dayKey(time.Now())})
			continue
		}
		if strings.TrimSpace(cred.Cookie) == "" {
			results = append(results, CheckinResult{AccountID: cred.AccountID, Label: cred.Label, Outcome: OutcomeAuthFailed, Message: "凭证缺少 cookie", At: time.Now(), Day: dayKey(time.Now())})
			continue
		}
		results = append(results, s.checkinAccount(ctx, cred, cfg))
	}
	return results
}

func logLevelFor(result CheckinResult) string {
	switch result.Outcome {
	case OutcomeSuccess, OutcomeAlready:
		return "info"
	case OutcomeSkipped:
		return "debug"
	default:
		return "warn"
	}
}
