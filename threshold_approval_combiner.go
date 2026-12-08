package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering approval operations and combining shares.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrOperationNotFound = errors.New("operation not found")
	ErrOperationExists   = errors.New("operation already registered")
	ErrOperationSealed   = errors.New("operation already sealed")
	ErrInvalidThreshold  = errors.New("invalid threshold")
	ErrThresholdFixed    = errors.New("threshold is fixed")
	ErrUnknownSigner     = errors.New("signer not registered")
	ErrDigestMismatch    = errors.New("share digest mismatch")
	ErrOperationMismatch = errors.New("share belongs to another operation")
	ErrDuplicateShare    = errors.New("duplicate share")
	ErrShareExpired      = errors.New("share outside the collection window")
	ErrShareNotYetValid  = errors.New("share not yet valid")
	ErrThresholdNotMet   = errors.New("threshold not met")
	ErrBadSnapshot       = errors.New("malformed approval snapshot")
)

// ThresholdConfig carries the bound on how many signers one operation may
// register. A non-positive value means no bound.
type ThresholdConfig struct {
	MaxSigners int
}

// OperationSpec is the registration form of one approval operation.
type OperationSpec struct {
	OperationID string
	Digest      string
	Threshold   int
	Signers     []string
	NotBefore   int64
	NotAfter    int64
}

// Operation is a registered approval operation with its fixed threshold.
type Operation struct {
	OperationID string
	Digest      string
	Threshold   int
	Signers     []string
	NotBefore   int64
	NotAfter    int64
	Sealed      bool
}

// Share is one signer contribution bound to an operation digest.
type Share struct {
	OperationID string
	SignerID    string
	Digest      string
	KeyID       string
	IssuedAt    int64
	Payload     string
}

// CombinedSignature is the full signature produced once the threshold is met.
type CombinedSignature struct {
	OperationID string
	Digest      string
	Threshold   int
	Signers     []string
	Signature   string
	CombinedAt  int64
}

// ApprovalStats reports how many operations and shares were accepted or
// rejected.
type ApprovalStats struct {
	Operations         int
	Sealed             int
	AcceptedShares     int
	RejectedShares     int
	CombinedSignatures int
}

const (
	snapshotMagic         = "gsb/batch66-go-safety-auth-07/threshold-approval-combiner"
	snapshotFormatVersion = 1
	signatureHashPrefix   = "sha256:"
)

// operationRecord is the mutable internal state of one registered operation.
type operationRecord struct {
	spec     OperationSpec
	signers  map[string]struct{}
	shares   map[string]Share
	combined *CombinedSignature
	sealed   bool
}

// snapshotEnvelope is the versioned, self-describing snapshot payload.
type snapshotEnvelope struct {
	Magic      string              `json:"magic"`
	Version    int                 `json:"version"`
	Tick       int64               `json:"tick"`
	Stats      ApprovalStats       `json:"stats"`
	Operations []operationSnapshot `json:"operations"`
}

type operationSnapshot struct {
	Operation OperationSpec      `json:"operation"`
	Sealed    bool               `json:"sealed"`
	Shares    []Share            `json:"shares"`
	Combined  *CombinedSignature `json:"combined,omitempty"`
}

// ThresholdApprovalCombiner owns approval operations, their collected shares
// and the combined signatures.
type ThresholdApprovalCombiner struct {
	cfg     ThresholdConfig
	tick    int64
	mu      sync.Mutex
	ops     map[string]*operationRecord
	opOrder []string
	stats   ApprovalStats
}

// NewThresholdApprovalCombiner builds an empty combiner.
func NewThresholdApprovalCombiner(cfg ThresholdConfig) *ThresholdApprovalCombiner {
	return &ThresholdApprovalCombiner{
		cfg:     cfg,
		ops:     make(map[string]*operationRecord),
		opOrder: make([]string, 0),
	}
}

// Config returns the limits the combiner was built with.
func (c *ThresholdApprovalCombiner) Config() ThresholdConfig {
	return c.cfg
}

// SetTick moves the logical clock forward. Moving it backwards is rejected.
func (c *ThresholdApprovalCombiner) SetTick(tick int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if tick < c.tick {
		return ErrInvalidRequest
	}
	c.tick = tick
	return nil
}

// Tick returns the current logical clock.
func (c *ThresholdApprovalCombiner) Tick() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tick
}

// RegisterOperation registers one approval operation and fixes its threshold.
func (c *ThresholdApprovalCombiner) RegisterOperation(spec OperationSpec) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.ops[spec.OperationID]; exists {
		return ErrOperationExists
	}
	if err := validateOperationSpec(spec, c.cfg.MaxSigners); err != nil {
		return err
	}

	signers := make(map[string]struct{}, len(spec.Signers))
	for _, signerID := range spec.Signers {
		signers[signerID] = struct{}{}
	}
	storedSpec := spec
	storedSpec.Signers = append([]string(nil), spec.Signers...)

	c.ops[spec.OperationID] = &operationRecord{
		spec:    storedSpec,
		signers: signers,
		shares:  make(map[string]Share),
	}
	c.opOrder = append(c.opOrder, spec.OperationID)
	c.stats.Operations++
	return nil
}

// SetThreshold reports whether the threshold still equals the fixed value.
func (c *ThresholdApprovalCombiner) SetThreshold(opID string, threshold int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	op, ok := c.ops[opID]
	if !ok {
		return ErrOperationNotFound
	}
	if op.sealed || op.combined != nil {
		return ErrOperationSealed
	}
	if threshold == op.spec.Threshold {
		return nil
	}
	return ErrThresholdFixed
}

// Operation returns one registered operation.
func (c *ThresholdApprovalCombiner) Operation(opID string) (Operation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	op, ok := c.ops[opID]
	if !ok {
		return Operation{}, ErrOperationNotFound
	}
	return Operation{
		OperationID: op.spec.OperationID,
		Digest:      op.spec.Digest,
		Threshold:   op.spec.Threshold,
		Signers:     append([]string(nil), op.spec.Signers...),
		NotBefore:   op.spec.NotBefore,
		NotAfter:    op.spec.NotAfter,
		Sealed:      op.sealed || op.combined != nil,
	}, nil
}

// AddShare collects one signer share after checking its binding.
func (c *ThresholdApprovalCombiner) AddShare(opID string, share Share) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	reject := func(err error) error {
		c.stats.RejectedShares++
		return err
	}

	op, ok := c.ops[opID]
	if !ok {
		return reject(ErrOperationNotFound)
	}
	if op.sealed || op.combined != nil {
		return reject(ErrOperationSealed)
	}
	if isBlank(share.SignerID) {
		return reject(ErrInvalidRequest)
	}
	if share.OperationID != opID {
		return reject(ErrOperationMismatch)
	}
	if share.Digest != op.spec.Digest {
		return reject(ErrDigestMismatch)
	}
	if _, registered := op.signers[share.SignerID]; !registered {
		return reject(ErrUnknownSigner)
	}
	if err := validateShareWindow(op.spec, share.IssuedAt, c.tick); err != nil {
		return reject(err)
	}
	if _, duplicate := op.shares[share.SignerID]; duplicate {
		return reject(ErrDuplicateShare)
	}

	// Identity is the signer only: a second key from the same signer is the
	// same share and never counts as a second signature.
	op.shares[share.SignerID] = share
	c.stats.AcceptedShares++
	return nil
}

// Shares returns the accepted shares of one operation ordered by signer.
func (c *ThresholdApprovalCombiner) Shares(opID string) ([]Share, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	op, ok := c.ops[opID]
	if !ok {
		return nil, ErrOperationNotFound
	}
	return sortedShares(op.shares), nil
}

// LookupShare returns the accepted share of one signer.
func (c *ThresholdApprovalCombiner) LookupShare(opID, signerID string) (Share, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	op, ok := c.ops[opID]
	if !ok {
		return Share{}, false
	}
	share, ok := op.shares[signerID]
	return share, ok
}

// Combine verifies every collected share and produces the full signature.
func (c *ThresholdApprovalCombiner) Combine(opID string) (CombinedSignature, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	op, ok := c.ops[opID]
	if !ok {
		return CombinedSignature{}, ErrOperationNotFound
	}
	if op.combined != nil {
		return cloneCombined(op.combined), nil
	}

	// Verify every stored share individually before counting or concatenating
	// anything. Invalid shares are retained but do not count toward the
	// threshold.
	validShares := make([]Share, 0, len(op.shares))
	for _, share := range op.shares {
		if sharePassesVerification(op, share, c.tick) {
			validShares = append(validShares, share)
		}
	}
	sortSharesBySigner(validShares)

	distinctSigners := make(map[string]struct{}, len(validShares))
	for _, share := range validShares {
		distinctSigners[share.SignerID] = struct{}{}
	}
	if len(distinctSigners) < op.spec.Threshold {
		return CombinedSignature{}, ErrThresholdNotMet
	}

	signerIDs := make([]string, 0, len(validShares))
	for _, share := range validShares {
		signerIDs = append(signerIDs, share.SignerID)
	}

	result := CombinedSignature{
		OperationID: op.spec.OperationID,
		Digest:      op.spec.Digest,
		Threshold:   op.spec.Threshold,
		Signers:     signerIDs,
		Signature:   canonicalSignature(op.spec.Digest, op.spec.Threshold, validShares),
		CombinedAt:  c.tick,
	}
	op.combined = &result
	op.sealed = true
	c.stats.Sealed++
	c.stats.CombinedSignatures++
	return cloneCombined(op.combined), nil
}

// Stats reports accepted and rejected operation and share counts.
func (c *ThresholdApprovalCombiner) Stats() ApprovalStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// Snapshot exports operations, fixed thresholds, shares, combined signatures
// and the logical clock.
func (c *ThresholdApprovalCombiner) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	envelope := snapshotEnvelope{
		Magic:      snapshotMagic,
		Version:    snapshotFormatVersion,
		Tick:       c.tick,
		Stats:      c.stats,
		Operations: make([]operationSnapshot, 0, len(c.opOrder)),
	}
	for _, opID := range c.opOrder {
		op := c.ops[opID]
		entry := operationSnapshot{
			Operation: op.spec,
			Sealed:    op.sealed || op.combined != nil,
			Shares:    sortedShares(op.shares),
		}
		if op.combined != nil {
			combined := cloneCombined(op.combined)
			entry.Combined = &combined
		}
		envelope.Operations = append(envelope.Operations, entry)
	}

	return json.MarshalIndent(envelope, "", "  ")
}

// Restore replaces the whole combiner state from a snapshot. A malformed
// payload leaves the current state untouched.
func (c *ThresholdApprovalCombiner) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if isBlank(string(data)) {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotFormatVersion {
		return ErrBadSnapshot
	}

	newOps := make(map[string]*operationRecord, len(envelope.Operations))
	newOrder := make([]string, 0, len(envelope.Operations))
	for _, entry := range envelope.Operations {
		spec := entry.Operation
		if err := validateOperationSpec(spec, 0); err != nil {
			return ErrBadSnapshot
		}
		if _, duplicated := newOps[spec.OperationID]; duplicated {
			return ErrBadSnapshot
		}

		record := &operationRecord{
			spec:    spec,
			signers: make(map[string]struct{}, len(spec.Signers)),
			shares:  make(map[string]Share, len(entry.Shares)),
			sealed:  entry.Sealed,
		}
		for _, signerID := range spec.Signers {
			record.signers[signerID] = struct{}{}
		}
		for _, share := range entry.Shares {
			if isBlank(share.SignerID) {
				return ErrBadSnapshot
			}
			record.shares[share.SignerID] = share
		}
		if entry.Combined != nil {
			combined := cloneCombined(entry.Combined)
			record.combined = &combined
			record.sealed = true
		}

		newOps[spec.OperationID] = record
		newOrder = append(newOrder, spec.OperationID)
	}

	c.ops = newOps
	c.opOrder = newOrder
	c.tick = envelope.Tick
	c.stats = envelope.Stats
	return nil
}

// validateOperationSpec checks every registration rule except uniqueness,
// which the caller checks against the live operation map. A non-positive
// maxSigners disables the signer cap.
func validateOperationSpec(spec OperationSpec, maxSigners int) error {
	if isBlank(spec.OperationID) || isBlank(spec.Digest) {
		return ErrInvalidRequest
	}
	if len(spec.Signers) == 0 {
		return ErrInvalidRequest
	}

	seenSigners := make(map[string]struct{}, len(spec.Signers))
	for _, signerID := range spec.Signers {
		if isBlank(signerID) {
			return ErrInvalidRequest
		}
		if _, repeated := seenSigners[signerID]; repeated {
			return ErrInvalidRequest
		}
		seenSigners[signerID] = struct{}{}
	}

	if maxSigners > 0 && len(spec.Signers) > maxSigners {
		return ErrInvalidRequest
	}
	if spec.Threshold < 1 || spec.Threshold > len(spec.Signers) {
		return ErrInvalidThreshold
	}
	if spec.NotBefore < 0 {
		return ErrInvalidRequest
	}
	if spec.NotAfter < 0 || (spec.NotAfter != 0 && spec.NotAfter < spec.NotBefore) {
		return ErrInvalidRequest
	}
	return nil
}

// validateShareWindow enforces the share timestamp bounds: the issued moment
// must not precede NotBefore, must not lie in the future relative to the
// logical clock, and must stay strictly before NotAfter when an end is set.
func validateShareWindow(spec OperationSpec, issuedAt, clock int64) error {
	if issuedAt < spec.NotBefore || issuedAt > clock {
		return ErrShareNotYetValid
	}
	if spec.NotAfter != 0 && issuedAt >= spec.NotAfter {
		return ErrShareExpired
	}
	return nil
}

// sharePassesVerification re-checks one stored share against the fixed
// operation binding, registered signer set and time window at combine time.
func sharePassesVerification(op *operationRecord, share Share, clock int64) bool {
	if isBlank(share.SignerID) || share.OperationID != op.spec.OperationID {
		return false
	}
	if _, registered := op.signers[share.SignerID]; !registered {
		return false
	}
	if share.Digest != op.spec.Digest {
		return false
	}
	return validateShareWindow(op.spec, share.IssuedAt, clock) == nil
}

func sortedShares(shares map[string]Share) []Share {
	result := make([]Share, 0, len(shares))
	for _, share := range shares {
		result = append(result, share)
	}
	sortSharesBySigner(result)
	return result
}

func sortSharesBySigner(shares []Share) {
	sort.Slice(shares, func(i, j int) bool {
		return shares[i].SignerID < shares[j].SignerID
	})
}

func cloneCombined(source *CombinedSignature) CombinedSignature {
	if source == nil {
		return CombinedSignature{}
	}
	clone := *source
	clone.Signers = append([]string(nil), source.Signers...)
	return clone
}

// canonicalSignature derives the full signature from the fixed digest, the
// fixed threshold and the signer-sorted share contents, so the result is
// independent of collection order and of map iteration.
func canonicalSignature(digest string, threshold int, shares []Share) string {
	preimage := struct {
		Digest    string  `json:"digest"`
		Threshold int     `json:"threshold"`
		Shares    []Share `json:"shares"`
	}{
		Digest:    digest,
		Threshold: threshold,
		Shares:    shares,
	}
	raw, err := json.Marshal(preimage)
	if err != nil {
		raw = []byte(digest)
	}
	sum := sha256.Sum256(raw)
	return signatureHashPrefix + hex.EncodeToString(sum[:])
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
