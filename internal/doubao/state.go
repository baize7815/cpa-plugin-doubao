package doubao

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// accountState is the persisted per-account record used for idempotency and panel display.
type accountState struct {
	AccountID   string         `json:"account_id"`
	Label       string         `json:"label"`
	LastDay     string         `json:"last_day,omitempty"`
	LastOutcome CheckinOutcome `json:"last_outcome,omitempty"`
	LastMessage string         `json:"last_message,omitempty"`
	LastAmount  int            `json:"last_amount,omitempty"`
	LastAt      time.Time      `json:"last_at,omitempty"`
	// PlannedAt is today's randomly drawn execution time inside the window.
	PlannedAt  time.Time `json:"planned_at,omitempty"`
	PlannedDay string    `json:"planned_day,omitempty"`
	// Streak counts consecutive successful days, best effort.
	Streak int `json:"streak,omitempty"`
}

// doneToday reports whether this account already completed today's check-in.
func (s accountState) doneToday(day string) bool {
	return s.LastDay == day && (s.LastOutcome == OutcomeSuccess || s.LastOutcome == OutcomeAlready)
}

// stateFile is the whole persisted scheduler state.
type stateFile struct {
	Accounts map[string]*accountState `json:"accounts"`
}

// stateStore guards stateFile on disk.
type stateStore struct {
	mu   sync.Mutex
	path string
	data stateFile
}

func newStateStore(path string) *stateStore {
	s := &stateStore{path: path, data: stateFile{Accounts: map[string]*accountState{}}}
	s.load()
	return s
}

func (s *stateStore) load() {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var decoded stateFile
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return
	}
	if decoded.Accounts == nil {
		decoded.Accounts = map[string]*accountState{}
	}
	s.data = decoded
}

// save writes the state atomically: temp file then rename, so a crash never leaves a
// half-written file that would lose idempotency records.
func (s *stateStore) save() {
	if s.path == "" {
		return
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, s.path)
}

func (s *stateStore) get(accountID string) accountState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec, ok := s.data.Accounts[accountID]; ok && rec != nil {
		return *rec
	}
	return accountState{AccountID: accountID}
}

func (s *stateStore) ensure(accountID, label string) accountState {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.data.Accounts[accountID]
	if !ok || rec == nil {
		rec = &accountState{AccountID: accountID}
		s.data.Accounts[accountID] = rec
	}
	if label != "" {
		rec.Label = label
	}
	return *rec
}

// record stores a check-in result and updates the streak.
func (s *stateStore) record(result CheckinResult) accountState {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.data.Accounts[result.AccountID]
	if !ok || rec == nil {
		rec = &accountState{AccountID: result.AccountID}
		s.data.Accounts[result.AccountID] = rec
	}
	rec.Label = result.Label
	previousDay := rec.LastDay
	previousOK := rec.LastOutcome == OutcomeSuccess || rec.LastOutcome == OutcomeAlready
	rec.LastDay = result.Day
	rec.LastOutcome = result.Outcome
	rec.LastMessage = result.Message
	rec.LastAmount = result.Amount
	rec.LastAt = result.At
	if result.OK() {
		switch {
		case previousDay == result.Day && previousOK:
			// Same day re-run: streak unchanged.
		case previousDay == previousDayOf(result.Day) && previousOK:
			rec.Streak++
		default:
			rec.Streak = 1
		}
	}
	s.save()
	return *rec
}

// setPlan stores today's drawn execution time for an account.
func (s *stateStore) setPlan(accountID string, planned time.Time, day string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.data.Accounts[accountID]
	if !ok || rec == nil {
		rec = &accountState{AccountID: accountID}
		s.data.Accounts[accountID] = rec
	}
	rec.PlannedAt = planned
	rec.PlannedDay = day
	s.save()
}

// snapshot returns a stable, sorted copy of all account states for the panel.
func (s *stateStore) snapshot() []accountState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]accountState, 0, len(s.data.Accounts))
	for _, rec := range s.data.Accounts {
		if rec != nil {
			out = append(out, *rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountID < out[j].AccountID })
	return out
}

// forget drops an account that no longer has a credential, so the panel stays clean.
func (s *stateStore) forget(accountID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data.Accounts[accountID]; ok {
		delete(s.data.Accounts, accountID)
		s.save()
	}
}

// previousDayOf returns the calendar day before the given YYYY-MM-DD key.
func previousDayOf(day string) string {
	t, err := time.ParseInLocation("2006-01-02", day, shanghaiZone())
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, -1).Format("2006-01-02")
}
