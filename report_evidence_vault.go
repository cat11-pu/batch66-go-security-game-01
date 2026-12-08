package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors reported while collecting, sealing and adjudicating reports.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrReportExists      = errors.New("report already exists")
	ErrReportNotFound    = errors.New("report not found")
	ErrDuplicateEvidence = errors.New("duplicate evidence entry")
	ErrEvidenceBudget    = errors.New("evidence budget exhausted")
	ErrEmptyReport       = errors.New("report has no evidence")
	ErrSealedImmutable   = errors.New("sealed report is immutable")
	ErrNotSealed         = errors.New("report is not sealed")
	ErrNotReporter       = errors.New("only the reporter may withdraw")
	ErrDigestMismatch    = errors.New("root digest does not match the seal")
	ErrVerdictLocked     = errors.New("verdict outcome is locked")
	ErrTerminal          = errors.New("report already reached a terminal state")
	ErrWindowClosed      = errors.New("review window is closed")
	ErrBadSnapshot       = errors.New("malformed evidence snapshot")
)

// ReportState is the lifecycle position of one report.
type ReportState string

const (
	StateDraft     ReportState = "draft"
	StateReview    ReportState = "under_review"
	StateDecided   ReportState = "decided"
	StateWithdrawn ReportState = "withdrawn"
	StateClosed    ReportState = "window_closed"
)

// VaultConfig carries the review window length and the evidence entry budget.
// A non-positive MaxEvidence means the entry count is not bounded.
type VaultConfig struct {
	ReviewWindow time.Duration
	MaxEvidence  int
}

// EvidenceEntry is one piece of evidence registered on a draft report.
type EvidenceEntry struct {
	ID       string
	Category string
	Content  string
}

// Seal is the immutable result of sealing one report.
type Seal struct {
	ReportID   string
	RootDigest string
	SealedAt   time.Time
	Deadline   time.Time
}

// Verdict is the single terminal adjudication of one sealed report.
type Verdict struct {
	ReportID   string
	RootDigest string
	Outcome    string
	DecidedAt  time.Time
}

// VaultStats reports how many reports sit in each state.
type VaultStats struct {
	Drafts      int
	Sealed      int
	UnderReview int
	Decided     int
	Withdrawn   int
	Closed      int
	Entries     int
}

type reportRecord struct {
	reporter   string
	state      ReportState
	entries    []EvidenceEntry
	seal       Seal
	hasSeal    bool
	verdict    Verdict
	hasVerdict bool
}

// ReportEvidenceVault owns draft reports, their ordered evidence entries, the
// seal created on sealing and the single terminal adjudication or withdrawal.
type ReportEvidenceVault struct {
	cfg     VaultConfig
	now     time.Time
	mu      sync.Mutex
	reports map[string]*reportRecord
}

// NewReportEvidenceVault builds an empty vault.
func NewReportEvidenceVault(cfg VaultConfig) *ReportEvidenceVault {
	return &ReportEvidenceVault{
		cfg:     cfg,
		reports: make(map[string]*reportRecord),
	}
}

// Config returns the window length and entry budget the vault was built with.
func (v *ReportEvidenceVault) Config() VaultConfig {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cfg
}

// SetNow moves the module clock used to stamp seals, verdicts and the window.
func (v *ReportEvidenceVault) SetNow(now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.now = now
}

// Open starts a draft report owned by reporter.
func (v *ReportEvidenceVault) Open(reportID, reporter string) error {
	if strings.TrimSpace(reportID) == "" || strings.TrimSpace(reporter) == "" {
		return ErrInvalidRequest
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.reports[reportID]; ok {
		return ErrReportExists
	}
	v.reports[reportID] = &reportRecord{
		reporter: reporter,
		state:    StateDraft,
		entries:  make([]EvidenceEntry, 0),
	}
	return nil
}

// AddEvidence appends one entry to the draft of a report.
func (v *ReportEvidenceVault) AddEvidence(reportID string, entry EvidenceEntry) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	report, err := v.requireReport(reportID)
	if err != nil {
		return err
	}
	if report.state != StateDraft {
		return ErrSealedImmutable
	}
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.Category) == "" {
		return ErrInvalidRequest
	}
	for _, existing := range report.entries {
		if existing.ID == entry.ID {
			return ErrDuplicateEvidence
		}
	}
	if v.cfg.MaxEvidence > 0 && len(report.entries) >= v.cfg.MaxEvidence {
		return ErrEvidenceBudget
	}
	report.entries = append(report.entries, entry)
	return nil
}

// Seal fixes the ordered evidence entries, computes the root digest and starts
// the review window.
func (v *ReportEvidenceVault) Seal(reportID string) (Seal, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	report, err := v.requireReport(reportID)
	if err != nil {
		return Seal{}, err
	}
	if report.hasSeal {
		return report.seal, nil
	}
	if len(report.entries) == 0 {
		return Seal{}, ErrEmptyReport
	}

	seal := Seal{
		ReportID:   reportID,
		RootDigest: rootDigest(report.entries),
		SealedAt:   v.now,
		Deadline:   v.now.Add(v.cfg.ReviewWindow),
	}
	report.seal = seal
	report.hasSeal = true
	report.state = StateReview
	return seal, nil
}

// Withdraw moves a report under review to the withdrawn terminal state.
func (v *ReportEvidenceVault) Withdraw(reportID, reporter string) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	report, err := v.requireReport(reportID)
	if err != nil {
		return err
	}

	switch report.state {
	case StateDraft:
		if report.reporter != reporter {
			return ErrNotReporter
		}
		return ErrNotSealed
	case StateReview:
		if v.reviewClosed(report) {
			report.state = StateClosed
			return ErrWindowClosed
		}
		if report.reporter != reporter {
			return ErrNotReporter
		}
		report.state = StateWithdrawn
		return nil
	case StateWithdrawn, StateDecided:
		return ErrTerminal
	case StateClosed:
		return ErrWindowClosed
	default:
		return ErrInvalidRequest
	}
}

// SubmitVerdict adjudicates a sealed report whose root digest matches.
func (v *ReportEvidenceVault) SubmitVerdict(reportID, rootDigest, outcome string) (Verdict, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	report, err := v.requireReport(reportID)
	if err != nil {
		return Verdict{}, err
	}

	switch report.state {
	case StateDraft:
		return Verdict{}, ErrNotSealed
	case StateReview:
		if v.reviewClosed(report) {
			report.state = StateClosed
			return Verdict{}, ErrWindowClosed
		}
		if strings.TrimSpace(outcome) == "" {
			return Verdict{}, ErrInvalidRequest
		}
		if rootDigest != report.seal.RootDigest {
			return Verdict{}, ErrDigestMismatch
		}
		verdict := Verdict{
			ReportID:   reportID,
			RootDigest: report.seal.RootDigest,
			Outcome:    outcome,
			DecidedAt:  v.now,
		}
		report.verdict = verdict
		report.hasVerdict = true
		report.state = StateDecided
		return verdict, nil
	case StateDecided:
		if rootDigest != report.seal.RootDigest {
			return report.verdict, ErrDigestMismatch
		}
		if strings.TrimSpace(outcome) == "" {
			return report.verdict, ErrInvalidRequest
		}
		if outcome != report.verdict.Outcome {
			return report.verdict, ErrVerdictLocked
		}
		return report.verdict, nil
	case StateWithdrawn:
		return Verdict{}, ErrTerminal
	case StateClosed:
		return Verdict{}, ErrWindowClosed
	default:
		return Verdict{}, ErrInvalidRequest
	}
}

// SealInfo returns the seal of a report, whether or not it is still under
// review.
func (v *ReportEvidenceVault) SealInfo(reportID string) (Seal, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	report, ok := v.reports[reportID]
	if !ok || !report.hasSeal {
		return Seal{}, false
	}
	return report.seal, true
}

// Entries returns a copy of the evidence entries in registration order.
func (v *ReportEvidenceVault) Entries(reportID string) ([]EvidenceEntry, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	report, err := v.requireReport(reportID)
	if err != nil {
		return nil, err
	}
	return cloneEntries(report.entries), nil
}

// Status returns the current state of a report.
func (v *ReportEvidenceVault) Status(reportID string) (ReportState, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	report, err := v.requireReport(reportID)
	if err != nil {
		return "", err
	}
	if report.state == StateReview && v.reviewClosed(report) {
		report.state = StateClosed
	}
	return report.state, nil
}

// Remaining returns the time left before the absolute review deadline.
func (v *ReportEvidenceVault) Remaining(reportID string) (time.Duration, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	report, err := v.requireReport(reportID)
	if err != nil {
		return 0, err
	}
	if !report.hasSeal {
		return 0, ErrNotSealed
	}
	if report.state == StateClosed {
		return 0, ErrWindowClosed
	}
	if report.state == StateReview && v.reviewClosed(report) {
		report.state = StateClosed
		return 0, ErrWindowClosed
	}
	if !v.now.Before(report.seal.Deadline) {
		return 0, ErrWindowClosed
	}
	return report.seal.Deadline.Sub(v.now), nil
}

const snapshotVersion = 1

type snapshotReport struct {
	ID       string          `json:"id"`
	Reporter string          `json:"reporter"`
	State    ReportState     `json:"state"`
	Entries  []EvidenceEntry `json:"entries"`
	Seal     *Seal           `json:"seal,omitempty"`
	Verdict  *Verdict        `json:"verdict,omitempty"`
}

type vaultSnapshot struct {
	Version int              `json:"version"`
	Now     *time.Time       `json:"now"`
	Reports []snapshotReport `json:"reports"`
}

// Snapshot exports every report, seal, verdict and the absolute deadlines.
func (v *ReportEvidenceVault) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.expireReviews()
	reports := make([]snapshotReport, 0, len(v.reports))
	for _, reportID := range sortedReportIDs(v.reports) {
		report := v.reports[reportID]
		exported := snapshotReport{
			ID:       reportID,
			Reporter: report.reporter,
			State:    report.state,
			Entries:  cloneEntries(report.entries),
		}
		if report.hasSeal {
			seal := report.seal
			exported.Seal = &seal
		}
		if report.hasVerdict {
			verdict := report.verdict
			exported.Verdict = &verdict
		}
		reports = append(reports, exported)
	}
	now := v.now
	data, err := json.Marshal(vaultSnapshot{
		Version: snapshotVersion,
		Now:     &now,
		Reports: reports,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole vault state from a snapshot produced by Snapshot.
func (v *ReportEvidenceVault) Restore(data []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot vaultSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.Now == nil || snapshot.Reports == nil {
		return ErrBadSnapshot
	}

	restored := make(map[string]*reportRecord, len(snapshot.Reports))
	for _, exported := range snapshot.Reports {
		if strings.TrimSpace(exported.ID) == "" || strings.TrimSpace(exported.Reporter) == "" {
			return ErrBadSnapshot
		}
		if _, exists := restored[exported.ID]; exists {
			return ErrBadSnapshot
		}
		if exported.Entries == nil {
			return ErrBadSnapshot
		}

		record := &reportRecord{
			reporter: exported.Reporter,
			state:    exported.State,
			entries:  cloneEntries(exported.Entries),
		}
		seenEntries := make(map[string]struct{}, len(record.entries))
		for _, entry := range record.entries {
			if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.Category) == "" {
				return ErrBadSnapshot
			}
			if _, duplicate := seenEntries[entry.ID]; duplicate {
				return ErrBadSnapshot
			}
			seenEntries[entry.ID] = struct{}{}
		}

		switch exported.State {
		case StateDraft:
			if exported.Seal != nil || exported.Verdict != nil {
				return ErrBadSnapshot
			}
		case StateReview:
			if !validSnapshotSeal(exported.ID, exported.Seal) || exported.Verdict != nil || len(record.entries) == 0 {
				return ErrBadSnapshot
			}
			record.seal = *exported.Seal
			record.hasSeal = true
		case StateDecided:
			if !validSnapshotSeal(exported.ID, exported.Seal) || len(record.entries) == 0 {
				return ErrBadSnapshot
			}
			if !validSnapshotVerdict(exported.ID, exported.Seal, exported.Verdict) {
				return ErrBadSnapshot
			}
			record.seal = *exported.Seal
			record.hasSeal = true
			record.verdict = *exported.Verdict
			record.hasVerdict = true
		case StateWithdrawn, StateClosed:
			if !validSnapshotSeal(exported.ID, exported.Seal) || exported.Verdict != nil || len(record.entries) == 0 {
				return ErrBadSnapshot
			}
			record.seal = *exported.Seal
			record.hasSeal = true
		default:
			return ErrBadSnapshot
		}

		restored[exported.ID] = record
	}

	v.reports = restored
	v.now = *snapshot.Now
	v.expireReviews()
	return nil
}

// Stats reports report counts per state and the total number of entries.
func (v *ReportEvidenceVault) Stats() VaultStats {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.expireReviews()
	var stats VaultStats
	for _, report := range v.reports {
		switch report.state {
		case StateDraft:
			stats.Drafts++
		case StateReview:
			stats.UnderReview++
		case StateDecided:
			stats.Decided++
		case StateWithdrawn:
			stats.Withdrawn++
		case StateClosed:
			stats.Closed++
		}
		if report.hasSeal {
			stats.Sealed++
		}
		stats.Entries += len(report.entries)
	}
	return stats
}

func (v *ReportEvidenceVault) requireReport(reportID string) (*reportRecord, error) {
	report, ok := v.reports[reportID]
	if !ok {
		return nil, ErrReportNotFound
	}
	return report, nil
}

func (v *ReportEvidenceVault) reviewClosed(report *reportRecord) bool {
	return report.hasSeal && !v.now.Before(report.seal.Deadline)
}

func (v *ReportEvidenceVault) expireReviews() {
	for _, report := range v.reports {
		if report.state == StateReview && v.reviewClosed(report) {
			report.state = StateClosed
		}
	}
}

func cloneEntries(entries []EvidenceEntry) []EvidenceEntry {
	cloned := make([]EvidenceEntry, len(entries))
	copy(cloned, entries)
	return cloned
}

func sortedReportIDs(reports map[string]*reportRecord) []string {
	ids := make([]string, 0, len(reports))
	for reportID := range reports {
		ids = append(ids, reportID)
	}
	sort.Strings(ids)
	return ids
}

func validSnapshotSeal(reportID string, seal *Seal) bool {
	return seal != nil &&
		seal.ReportID == reportID &&
		seal.RootDigest != ""
}

func validSnapshotVerdict(reportID string, seal *Seal, verdict *Verdict) bool {
	return verdict != nil &&
		verdict.ReportID == reportID &&
		verdict.RootDigest == seal.RootDigest &&
		strings.TrimSpace(verdict.Outcome) != ""
}

func rootDigest(entries []EvidenceEntry) string {
	digest := sha256.New()
	writeField(digest, "report-evidence-root-v1")
	for _, entry := range entries {
		writeField(digest, entry.ID)
		writeField(digest, entry.Category)
		writeField(digest, contentDigest(entry.Content))
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func contentDigest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func writeField(digest hash.Hash, value string) {
	digest.Write([]byte(strconv.Itoa(len(value))))
	digest.Write([]byte{0})
	digest.Write([]byte(value))
}
