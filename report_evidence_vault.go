package task

import (
	"errors"
	"sync"
	"time"
)

// errNotImplemented marks behaviour that still has to be supplied.
var errNotImplemented = errors.New("not implemented")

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

// ReportEvidenceVault owns draft reports, their ordered evidence entries, the
// seal created on sealing and the single terminal adjudication or withdrawal.
type ReportEvidenceVault struct {
	cfg VaultConfig
	now time.Time
	mu  sync.Mutex
}

// NewReportEvidenceVault builds an empty vault.
func NewReportEvidenceVault(cfg VaultConfig) *ReportEvidenceVault {
	return &ReportEvidenceVault{cfg: cfg}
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
	return errNotImplemented
}

// AddEvidence appends one entry to the draft of a report.
func (v *ReportEvidenceVault) AddEvidence(reportID string, entry EvidenceEntry) error {
	return errNotImplemented
}

// Seal fixes the ordered evidence entries, computes the root digest and starts
// the review window.
func (v *ReportEvidenceVault) Seal(reportID string) (Seal, error) {
	return Seal{}, errNotImplemented
}

// Withdraw moves a report under review to the withdrawn terminal state.
func (v *ReportEvidenceVault) Withdraw(reportID, reporter string) error {
	return errNotImplemented
}

// SubmitVerdict adjudicates a sealed report whose root digest matches.
func (v *ReportEvidenceVault) SubmitVerdict(reportID, rootDigest, outcome string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// SealInfo returns the seal of a report, whether or not it is still under
// review.
func (v *ReportEvidenceVault) SealInfo(reportID string) (Seal, bool) {
	return Seal{}, false
}

// Entries returns a copy of the evidence entries in registration order.
func (v *ReportEvidenceVault) Entries(reportID string) ([]EvidenceEntry, error) {
	return nil, errNotImplemented
}

// Status returns the current state of a report.
func (v *ReportEvidenceVault) Status(reportID string) (ReportState, error) {
	return "", errNotImplemented
}

// Remaining returns the time left before the absolute review deadline.
func (v *ReportEvidenceVault) Remaining(reportID string) (time.Duration, error) {
	return 0, errNotImplemented
}

// Snapshot exports every report, seal, verdict and the absolute deadlines.
func (v *ReportEvidenceVault) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole vault state from a snapshot produced by Snapshot.
func (v *ReportEvidenceVault) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports report counts per state and the total number of entries.
func (v *ReportEvidenceVault) Stats() VaultStats {
	return VaultStats{}
}
