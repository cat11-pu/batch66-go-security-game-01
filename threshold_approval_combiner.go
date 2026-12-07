package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// ThresholdApprovalCombiner owns approval operations, their collected shares
// and the combined signatures.
type ThresholdApprovalCombiner struct {
	cfg  ThresholdConfig
	tick int64
	mu   sync.Mutex
}

// NewThresholdApprovalCombiner builds an empty combiner.
func NewThresholdApprovalCombiner(cfg ThresholdConfig) *ThresholdApprovalCombiner {
	return &ThresholdApprovalCombiner{cfg: cfg}
}

// Config returns the limits the combiner was built with.
func (c *ThresholdApprovalCombiner) Config() ThresholdConfig {
	return c.cfg
}

// SetTick moves the logical clock forward. Moving it backwards is rejected.
func (c *ThresholdApprovalCombiner) SetTick(tick int64) error {
	return errNotImplemented
}

// Tick returns the current logical clock.
func (c *ThresholdApprovalCombiner) Tick() int64 {
	return c.tick
}

// RegisterOperation registers one approval operation and fixes its threshold.
func (c *ThresholdApprovalCombiner) RegisterOperation(spec OperationSpec) error {
	return errNotImplemented
}

// SetThreshold reports whether the threshold still equals the fixed value.
func (c *ThresholdApprovalCombiner) SetThreshold(opID string, threshold int) error {
	return errNotImplemented
}

// Operation returns one registered operation.
func (c *ThresholdApprovalCombiner) Operation(opID string) (Operation, error) {
	return Operation{}, errNotImplemented
}

// AddShare collects one signer share after checking its binding.
func (c *ThresholdApprovalCombiner) AddShare(opID string, share Share) error {
	return errNotImplemented
}

// Shares returns the accepted shares of one operation ordered by signer.
func (c *ThresholdApprovalCombiner) Shares(opID string) ([]Share, error) {
	return nil, errNotImplemented
}

// LookupShare returns the accepted share of one signer.
func (c *ThresholdApprovalCombiner) LookupShare(opID, signerID string) (Share, bool) {
	return Share{}, false
}

// Combine verifies every collected share and produces the full signature.
func (c *ThresholdApprovalCombiner) Combine(opID string) (CombinedSignature, error) {
	return CombinedSignature{}, errNotImplemented
}

// Stats reports accepted and rejected operation and share counts.
func (c *ThresholdApprovalCombiner) Stats() ApprovalStats {
	return ApprovalStats{}
}

// Snapshot exports operations, fixed thresholds, shares, combined signatures
// and the logical clock.
func (c *ThresholdApprovalCombiner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole combiner state from a snapshot.
func (c *ThresholdApprovalCombiner) Restore(data []byte) error {
	return errNotImplemented
}
