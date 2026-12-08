package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Errors reported while registering federated requests and binding receipts.
var (
	ErrInvalidRequest   = errors.New("invalid federated request")
	ErrRequestExists    = errors.New("federated request already registered")
	ErrRequestNotFound  = errors.New("federated request not found")
	ErrRequestExpired   = errors.New("federated request expired")
	ErrPendingBudget    = errors.New("pending request budget exhausted")
	ErrReceiptReplayed  = errors.New("receipt already consumed")
	ErrReplyMismatch    = errors.New("reply address mismatch")
	ErrContextMismatch  = errors.New("context mismatch")
	ErrIssuerMismatch   = errors.New("issuer mismatch")
	ErrSignatureInvalid = errors.New("receipt signature invalid")
	ErrAliasConflict    = errors.New("issuer alias conflict")
	ErrBadSnapshot      = errors.New("malformed federated snapshot")
)

// WsFedConfig carries the pending request bound and the receipt window.
// A non-positive MaxPending means no bound; a non-positive ReceiptWindow
// means pending requests never expire.
type WsFedConfig struct {
	MaxPending    int
	ReceiptWindow time.Duration
}

// WsFedRequest is one federated request whose reply address, context value
// and issuer are registered before any receipt can be accepted.
type WsFedRequest struct {
	RequestID    string
	ReplyAddress string
	Context      string
	Issuer       string
	RegisteredAt time.Time
}

// WsFedReceipt is one reply returned by the identity provider.
type WsFedReceipt struct {
	RequestID      string
	ReplyAddress   string
	Context        string
	Issuer         string
	SignatureValid bool
}

// WsFedSession is the local session created after all bindings match.
type WsFedSession struct {
	RequestID string
	SessionID string
	Issuer    string
	IssuedAt  time.Time
}

// WsFedStats reports the current binding occupancy and outcome counters.
type WsFedStats struct {
	Pending  int
	Consumed int
	Rejected int
	Expired  int
}

const (
	wsFedSnapshotMagic   = "gsb/batch66-go-safety-auth-16/ws_fed_reply_binding"
	wsFedSnapshotVersion = 1
)

type wsFedRecordStatus int

const (
	wsFedPending wsFedRecordStatus = iota
	wsFedConsumed
	wsFedExpired
)

// wsFedRecord keeps one registered request together with its lifecycle
// state and the session produced when its receipt was consumed.
type wsFedRecord struct {
	Request    WsFedRequest      `json:"request"`
	Status     wsFedRecordStatus `json:"status"`
	Session    WsFedSession      `json:"session"`
	ConsumedAt time.Time         `json:"consumed_at"`
}

// wsFedSnapshot is the versioned, self-describing serialization of the
// whole binding state.
type wsFedSnapshot struct {
	Magic      string            `json:"magic"`
	Version    int               `json:"version"`
	Config     WsFedConfig       `json:"config"`
	Now        time.Time         `json:"now"`
	SessionSeq uint64            `json:"session_seq"`
	Records    []*wsFedRecord    `json:"records"`
	Aliases    map[string]string `json:"aliases"`
	Stats      WsFedStats        `json:"stats"`
}

// WsFedReplyBinding owns pending federated requests, consumed receipts,
// issuer aliases and the sessions issued for bound receipts.
type WsFedReplyBinding struct {
	cfg        WsFedConfig
	now        time.Time
	mu         sync.Mutex
	records    map[string]*wsFedRecord
	aliases    map[string]string
	sessionSeq uint64
	stats      WsFedStats
}

// NewWsFedReplyBinding builds an empty binding with the given configuration.
func NewWsFedReplyBinding(cfg WsFedConfig) *WsFedReplyBinding {
	return &WsFedReplyBinding{
		cfg:     cfg,
		records: make(map[string]*wsFedRecord),
		aliases: make(map[string]string),
	}
}

// Config returns the limits the binding was built with.
func (b *WsFedReplyBinding) Config() WsFedConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// SetNow moves the module clock used for registration and expiry checks.
func (b *WsFedReplyBinding) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

// clockLocked returns the configured module clock, falling back to the wall
// clock only when SetNow has never been called.
func (b *WsFedReplyBinding) clockLocked() time.Time {
	if b.now.IsZero() {
		return time.Now()
	}
	return b.now
}

// withinWindowLocked reports whether a request registered at registeredAt is
// still inside ReceiptWindow. A non-positive window never expires and the
// exact window boundary remains submittable (elapsed == window is valid).
func (b *WsFedReplyBinding) withinWindowLocked(registeredAt time.Time, now time.Time) bool {
	if b.cfg.ReceiptWindow <= 0 || registeredAt.IsZero() {
		return true
	}
	return now.Sub(registeredAt) <= b.cfg.ReceiptWindow
}

// normalizeIssuerLocked resolves an issuer string through the alias table to
// its canonical name. Only registered aliases are translated; unknown names
// are returned verbatim so unregistered aliases never equate two issuers.
func (b *WsFedReplyBinding) normalizeIssuerLocked(name string) string {
	visited := make(map[string]struct{})
	current := name
	for {
		canonical, ok := b.aliases[current]
		if !ok {
			return current
		}
		if _, repeated := visited[current]; repeated {
			return current
		}
		visited[current] = struct{}{}
		current = canonical
	}
}

// expireRecordLocked moves a pending record to the expired state and updates
// the counters exactly once.
func (b *WsFedReplyBinding) expireRecordLocked(rec *wsFedRecord) {
	if rec.Status != wsFedPending {
		return
	}
	rec.Status = wsFedExpired
	b.stats.Pending--
	b.stats.Expired++
}

// RegisterIssuerAlias records that alias and canonical identify the same
// issuer. An alias may only point at one canonical name.
func (b *WsFedReplyBinding) RegisterIssuerAlias(alias, canonical string) error {
	if alias == "" || canonical == "" || alias == canonical {
		return ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if existing, ok := b.aliases[alias]; ok {
		if existing == canonical {
			return nil
		}
		return ErrAliasConflict
	}
	b.aliases[alias] = canonical
	return nil
}

// RegisterRequest records one pending request with its reply address,
// context value and issuer.
func (b *WsFedReplyBinding) RegisterRequest(req WsFedRequest) error {
	if req.RequestID == "" || req.ReplyAddress == "" || req.Context == "" || req.Issuer == "" {
		return ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.records[req.RequestID]; exists {
		return ErrRequestExists
	}
	if b.cfg.MaxPending > 0 && b.stats.Pending >= b.cfg.MaxPending {
		return ErrPendingBudget
	}
	req.RegisteredAt = b.clockLocked()
	b.records[req.RequestID] = &wsFedRecord{
		Request: req,
		Status:  wsFedPending,
	}
	b.stats.Pending++
	return nil
}

// Lookup returns a request that is still pending and not yet expired.
func (b *WsFedReplyBinding) Lookup(requestID string) (WsFedRequest, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rec, ok := b.records[requestID]
	if !ok || rec.Status != wsFedPending {
		return WsFedRequest{}, false
	}
	if !b.withinWindowLocked(rec.Request.RegisteredAt, b.clockLocked()) {
		b.expireRecordLocked(rec)
		return WsFedRequest{}, false
	}
	return rec.Request, true
}

// Receipt compares a receipt against the pending request and, when every
// binding matches, consumes the request and returns the created session.
// The whole resolve-and-consume sequence runs under one mutex so a request
// can be consumed by at most one concurrent receipt.
func (b *WsFedReplyBinding) Receipt(rec WsFedReceipt) (WsFedSession, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.clockLocked()

	target, exists := b.records[rec.RequestID]
	if !exists {
		b.stats.Rejected++
		return WsFedSession{}, ErrRequestNotFound
	}

	if target.Status == wsFedConsumed {
		b.stats.Rejected++
		return WsFedSession{}, ErrReceiptReplayed
	}

	if target.Status == wsFedExpired || !b.withinWindowLocked(target.Request.RegisteredAt, now) {
		b.expireRecordLocked(target)
		return WsFedSession{}, ErrRequestExpired
	}

	// The signature verdict comes from external verification. A negative
	// verdict stops processing before any address, context or issuer compare.
	if !rec.SignatureValid {
		b.stats.Rejected++
		return WsFedSession{}, ErrSignatureInvalid
	}

	// A missing/empty context is an illegal receipt; a non-empty but altered
	// context is a binding mismatch.
	if rec.Context == "" {
		b.stats.Rejected++
		return WsFedSession{}, ErrInvalidRequest
	}

	// Reply address is compared verbatim: no prefix, wildcard, case or
	// query-parameter-order normalization.
	if rec.ReplyAddress != target.Request.ReplyAddress {
		b.stats.Rejected++
		return WsFedSession{}, ErrReplyMismatch
	}

	// Context must be returned byte-for-byte from the registered request.
	if rec.Context != target.Request.Context {
		b.stats.Rejected++
		return WsFedSession{}, ErrContextMismatch
	}

	// Issuers are compared only after alias-table normalization.
	if b.normalizeIssuerLocked(rec.Issuer) != b.normalizeIssuerLocked(target.Request.Issuer) {
		b.stats.Rejected++
		return WsFedSession{}, ErrIssuerMismatch
	}

	// Every binding matches: consume this request exactly once and issue
	// the session bound to it.
	b.sessionSeq++
	session := WsFedSession{
		RequestID: target.Request.RequestID,
		SessionID: fmt.Sprintf("wsfed-session-%d", b.sessionSeq),
		Issuer:    b.normalizeIssuerLocked(target.Request.Issuer),
		IssuedAt:  now,
	}
	target.Status = wsFedConsumed
	target.Session = session
	target.ConsumedAt = now
	b.stats.Pending--
	b.stats.Consumed++
	return session, nil
}

// Expire marks every pending request older than the receipt window and
// returns how many requests it expired.
func (b *WsFedReplyBinding) Expire() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clockLocked()
	expired := 0
	for _, rec := range b.records {
		if rec.Status == wsFedPending && !b.withinWindowLocked(rec.Request.RegisteredAt, now) {
			b.expireRecordLocked(rec)
			expired++
		}
	}
	return expired
}

// Stats reports pending, consumed, rejected and expired counts.
func (b *WsFedReplyBinding) Stats() WsFedStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Snapshot exports pending requests, consumed records, issuer aliases and
// counters.
func (b *WsFedReplyBinding) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snap := wsFedSnapshot{
		Magic:      wsFedSnapshotMagic,
		Version:    wsFedSnapshotVersion,
		Config:     b.cfg,
		Now:        b.clockLocked(),
		SessionSeq: b.sessionSeq,
		Aliases:    make(map[string]string, len(b.aliases)),
		Stats:      b.stats,
	}
	for alias, canonical := range b.aliases {
		snap.Aliases[alias] = canonical
	}
	snap.Records = make([]*wsFedRecord, 0, len(b.records))
	for _, rec := range b.records {
		copied := *rec
		snap.Records = append(snap.Records, &copied)
	}
	return json.Marshal(snap)
}

// Restore replaces the whole binding state from a snapshot. Any unreadable or
// unrecognized payload returns ErrBadSnapshot and leaves the live state
// untouched.
func (b *WsFedReplyBinding) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap wsFedSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != wsFedSnapshotMagic || snap.Version != wsFedSnapshotVersion {
		return ErrBadSnapshot
	}

	records := make(map[string]*wsFedRecord, len(snap.Records))
	for _, rec := range snap.Records {
		if rec == nil || rec.Request.RequestID == "" {
			return ErrBadSnapshot
		}
		if rec.Status < wsFedPending || rec.Status > wsFedExpired {
			return ErrBadSnapshot
		}
		copied := *rec
		records[copied.Request.RequestID] = &copied
	}
	aliases := make(map[string]string, len(snap.Aliases))
	for alias, canonical := range snap.Aliases {
		if alias == "" || canonical == "" || alias == canonical {
			return ErrBadSnapshot
		}
		aliases[alias] = canonical
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = snap.Config
	b.now = snap.Now
	b.sessionSeq = snap.SessionSeq
	b.records = records
	b.aliases = aliases
	b.stats = snap.Stats
	return nil
}
