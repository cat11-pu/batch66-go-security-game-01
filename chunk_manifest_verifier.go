package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Errors reported while parsing a chunk manifest, fetching its chunks and
// binding the root digest to a signature.
var (
	ErrBadManifest        = errors.New("malformed chunk manifest")
	ErrChunkCountMismatch = errors.New("chunk count does not match file size")
	ErrChunkCoverage      = errors.New("chunk indexes are not a contiguous coverage")
	ErrChunkLength        = errors.New("chunk length does not match the manifest")
	ErrChunkDigest        = errors.New("chunk digest mismatch")
	ErrFetchLimit         = errors.New("chunk fetch attempts exhausted")
	ErrRootDigest         = errors.New("root digest mismatch")
	ErrRootSignature      = errors.New("root digest is not bound to a signature")
	ErrLimitExceeded      = errors.New("manifest limit exceeded")
	ErrBadSnapshot        = errors.New("malformed verifier snapshot")
)

// VerifyConfig carries the hard bounds applied to one manifest and to the
// number of times a single chunk may be fetched again. A non-positive bound
// means no bound.
type VerifyConfig struct {
	MaxChunks        int
	MaxChunkSize     int
	MaxFetchAttempts int
}

// ChunkSpec is one chunk declared by the manifest.
type ChunkSpec struct {
	Index  int    `json:"index"`
	Length int    `json:"length"`
	Digest string `json:"digest"`
}

// Manifest is the declared layout of one file.
type Manifest struct {
	FileSize    int         `json:"file_size"`
	ChunkSize   int         `json:"chunk_size"`
	TotalChunks int         `json:"total_chunks"`
	Chunks      []ChunkSpec `json:"chunks"`
	RootDigest  string      `json:"root_digest"`
}

// Fetcher returns the payload of one chunk. Attempt starts at 1 for the first
// fetch of a chunk.
type Fetcher func(index, attempt int) ([]byte, error)

// VerifyResult reports the outcome of one whole-file verification.
type VerifyResult struct {
	Accepted   bool
	Chunks     int
	Fetches    int
	RootDigest string
	Signature  string
}

// VerifyStats reports counters kept by the verifier.
type VerifyStats struct {
	Parsed   int
	Accepted int
	Rejected int
	Fetches  int
}

const snapshotVersion = 1

type snapshotData struct {
	Version    int          `json:"version"`
	Config     VerifyConfig `json:"config"`
	Stats      VerifyStats  `json:"stats"`
	Bound      bool         `json:"bound"`
	RootDigest string       `json:"root_digest"`
	Signature  string       `json:"signature"`
}

type verificationOutcome struct {
	result   VerifyResult
	chunks   [][]byte
	attempts []int
}

// ChunkManifestVerifier validates a chunk manifest, checks every chunk against
// its digest, proves contiguous coverage and binds the derived root digest to a
// previously registered signature.
type ChunkManifestVerifier struct {
	cfg   VerifyConfig
	mu    sync.Mutex
	stats VerifyStats
	root  string
	sig   string
	bound bool
}

// NewChunkManifestVerifier builds an empty verifier with the given bounds.
func NewChunkManifestVerifier(cfg VerifyConfig) *ChunkManifestVerifier {
	return &ChunkManifestVerifier{cfg: cfg}
}

// Config returns the bounds the verifier was built with.
func (v *ChunkManifestVerifier) Config() VerifyConfig {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cfg
}

// ParseManifest decodes and structurally validates a manifest payload.
func (v *ChunkManifestVerifier) ParseManifest(data []byte) (Manifest, error) {
	m, err := parseManifest(data)
	if err != nil {
		return Manifest{}, err
	}

	v.mu.Lock()
	v.stats.Parsed++
	v.mu.Unlock()
	return m, nil
}

// ValidateManifest checks the declared chunk count, chunk lengths, coverage and
// configured bounds.
func (v *ChunkManifestVerifier) ValidateManifest(m Manifest) error {
	v.mu.Lock()
	cfg := v.cfg
	v.mu.Unlock()
	return validateManifest(m, cfg)
}

// VerifyChunk checks one fetched payload against the manifest entry for index.
func (v *ChunkManifestVerifier) VerifyChunk(m Manifest, index int, payload []byte) error {
	return verifyChunk(m, index, payload)
}

// FetchAndVerify fetches every chunk in order, verifies each chunk immediately
// and derives the root digest only after the whole coverage passed.
func (v *ChunkManifestVerifier) FetchAndVerify(m Manifest, fetch Fetcher) (VerifyResult, error) {
	outcome, err := v.runVerification(m, fetch)
	if err != nil {
		v.incrementRejected()
		return VerifyResult{}, err
	}

	v.incrementAccepted()
	return outcome.result, nil
}

// Assemble returns the verified file bytes. Nothing usable is returned until
// the root digest and its signature binding have both passed.
func (v *ChunkManifestVerifier) Assemble(m Manifest, fetch Fetcher) ([]byte, error) {
	outcome, err := v.runVerification(m, fetch)
	if err != nil {
		v.incrementRejected()
		return nil, err
	}

	v.incrementAccepted()
	return concatenateChunks(outcome.chunks), nil
}

// BindSignature registers the only root digest this verifier will accept and
// the signature that accompanies it.
func (v *ChunkManifestVerifier) BindSignature(rootDigest, signature string) error {
	if !isLowerHexDigest(rootDigest) || signature == "" {
		return fmt.Errorf("%w: root digest must be 64 lowercase hex characters and signature must be non-empty", ErrRootSignature)
	}

	v.mu.Lock()
	v.root = rootDigest
	v.sig = signature
	v.bound = true
	v.mu.Unlock()
	return nil
}

// BoundSignature returns the currently registered root digest and signature.
func (v *ChunkManifestVerifier) BoundSignature() (string, string, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.root, v.sig, v.bound
}

// Stats reports parse, accept, reject and fetch counters.
func (v *ChunkManifestVerifier) Stats() VerifyStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.stats
}

// Snapshot exports the configured bounds, the signature binding and counters.
func (v *ChunkManifestVerifier) Snapshot() ([]byte, error) {
	v.mu.Lock()
	snapshot := snapshotData{
		Version:    snapshotVersion,
		Config:     v.cfg,
		Stats:      v.stats,
		Bound:      v.bound,
		RootDigest: v.root,
		Signature:  v.sig,
	}
	v.mu.Unlock()

	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("%w: cannot encode state: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the verifier state from a snapshot. A malformed snapshot
// leaves the current configuration, binding and statistics untouched.
func (v *ChunkManifestVerifier) Restore(data []byte) error {
	var snapshot snapshotData
	if len(data) == 0 {
		return fmt.Errorf("%w: empty snapshot", ErrBadSnapshot)
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: invalid JSON: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(snapshot); err != nil {
		return err
	}

	v.mu.Lock()
	v.cfg = snapshot.Config
	v.stats = snapshot.Stats
	v.bound = snapshot.Bound
	v.root = snapshot.RootDigest
	v.sig = snapshot.Signature
	v.mu.Unlock()
	return nil
}

func (v *ChunkManifestVerifier) runVerification(m Manifest, fetch Fetcher) (verificationOutcome, error) {
	if fetch == nil {
		return verificationOutcome{}, errors.New("task: chunk fetcher is nil")
	}

	cfg := v.Config()
	if err := validateManifest(m, cfg); err != nil {
		return verificationOutcome{}, err
	}

	chunkCount := len(m.Chunks)
	attempts := make([]int, chunkCount)
	verifiedChunks := make([][]byte, chunkCount)
	totalFetches := 0

	for index := 0; index < chunkCount; index++ {
		for attempt := 1; ; attempt++ {
			if cfg.MaxFetchAttempts > 0 && attempt > cfg.MaxFetchAttempts {
				return verificationOutcome{}, fmt.Errorf(
					"%w: chunk %d exceeded MaxFetchAttempts=%d",
					ErrFetchLimit, index, cfg.MaxFetchAttempts,
				)
			}

			payload, fetchErr := fetch(index, attempt)
			totalFetches++
			v.addFetches(1)
			if fetchErr != nil {
				return verificationOutcome{}, fmt.Errorf(
					"fetch chunk %d on attempt %d failed: %w",
					index, attempt, fetchErr,
				)
			}

			if err := verifyChunk(m, index, payload); err == nil {
				attempts[index] = attempt
				verifiedChunks[index] = payload
				break
			} else if errors.Is(err, ErrChunkDigest) {
				if cfg.MaxFetchAttempts <= 0 || attempt < cfg.MaxFetchAttempts {
					continue
				}
				return verificationOutcome{}, fmt.Errorf(
					"%w: chunk %d still has a digest mismatch after %d attempt(s): %w",
					ErrFetchLimit, index, attempt, err,
				)
			} else {
				return verificationOutcome{}, err
			}
		}
	}

	derivedRoot := deriveRootDigest(m.Chunks)
	if derivedRoot != m.RootDigest {
		return verificationOutcome{}, fmt.Errorf(
			"%w: declared root %q does not match derived root %q",
			ErrRootDigest, m.RootDigest, derivedRoot,
		)
	}

	signature, err := v.boundSignatureForRoot(derivedRoot)
	if err != nil {
		return verificationOutcome{}, err
	}

	result := VerifyResult{
		Accepted:   true,
		Chunks:     chunkCount,
		Fetches:    totalFetches,
		RootDigest: derivedRoot,
		Signature:  signature,
	}
	return verificationOutcome{
		result:   result,
		chunks:   verifiedChunks,
		attempts: attempts,
	}, nil
}

func (v *ChunkManifestVerifier) boundSignatureForRoot(rootDigest string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if !v.bound || v.root != rootDigest || v.sig == "" {
		return "", fmt.Errorf(
			"%w: derived root %q has no matching non-empty signature binding",
			ErrRootSignature, rootDigest,
		)
	}
	return v.sig, nil
}

func (v *ChunkManifestVerifier) addFetches(count int) {
	v.mu.Lock()
	v.stats.Fetches += count
	v.mu.Unlock()
}

func (v *ChunkManifestVerifier) incrementAccepted() {
	v.mu.Lock()
	v.stats.Accepted++
	v.mu.Unlock()
}

func (v *ChunkManifestVerifier) incrementRejected() {
	v.mu.Lock()
	v.stats.Rejected++
	v.mu.Unlock()
}

func parseManifest(data []byte) (Manifest, error) {
	if len(data) == 0 {
		return Manifest{}, ErrBadManifest
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return Manifest{}, fmt.Errorf("%w: JSON decode failed: %v", ErrBadManifest, err)
	}

	requiredFields := []string{"file_size", "chunk_size", "total_chunks", "chunks", "root_digest"}
	for _, field := range requiredFields {
		raw, exists := fields[field]
		if !exists || isJSONNull(raw) {
			return Manifest{}, fmt.Errorf("%w: missing or null field %q", ErrBadManifest, field)
		}
	}

	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("%w: manifest decode failed: %v", ErrBadManifest, err)
	}
	if m.FileSize < 0 || m.ChunkSize <= 0 || m.TotalChunks < 0 {
		return Manifest{}, fmt.Errorf("%w: numeric layout fields are invalid", ErrBadManifest)
	}
	if !isLowerHexDigest(m.RootDigest) {
		return Manifest{}, fmt.Errorf("%w: root_digest must be 64 lowercase hexadecimal characters", ErrBadManifest)
	}

	var chunkFields []map[string]json.RawMessage
	if err := json.Unmarshal(fields["chunks"], &chunkFields); err != nil {
		return Manifest{}, fmt.Errorf("%w: chunks must be an array: %v", ErrBadManifest, err)
	}
	if len(chunkFields) != len(m.Chunks) {
		return Manifest{}, fmt.Errorf("%w: chunk field count does not match decoded chunks", ErrBadManifest)
	}

	requiredChunkFields := []string{"index", "length", "digest"}
	for i, chunkField := range chunkFields {
		for _, field := range requiredChunkFields {
			raw, exists := chunkField[field]
			if !exists || isJSONNull(raw) {
				return Manifest{}, fmt.Errorf("%w: chunk %d missing or null field %q", ErrBadManifest, i, field)
			}
		}
		if !isLowerHexDigest(m.Chunks[i].Digest) {
			return Manifest{}, fmt.Errorf("%w: chunk %d digest must be 64 lowercase hexadecimal characters", ErrBadManifest, i)
		}
	}

	return m, nil
}

func validateManifest(m Manifest, cfg VerifyConfig) error {
	if m.FileSize < 0 || m.ChunkSize <= 0 || m.TotalChunks < 0 {
		return fmt.Errorf("%w: file size and chunk size must be positive", ErrBadManifest)
	}

	expectedChunks := expectedChunkCount(m.FileSize, m.ChunkSize)
	if m.TotalChunks != expectedChunks || len(m.Chunks) != expectedChunks {
		return fmt.Errorf(
			"%w: file_size=%d chunk_size=%d requires %d chunks, total_chunks=%d array_len=%d",
			ErrChunkCountMismatch, m.FileSize, m.ChunkSize, expectedChunks,
			m.TotalChunks, len(m.Chunks),
		)
	}

	if cfg.MaxChunks > 0 && m.TotalChunks > cfg.MaxChunks {
		return fmt.Errorf("%w: chunk count %d exceeds MaxChunks=%d", ErrLimitExceeded, m.TotalChunks, cfg.MaxChunks)
	}
	if cfg.MaxChunkSize > 0 && m.ChunkSize > cfg.MaxChunkSize {
		return fmt.Errorf("%w: fixed chunk size %d exceeds MaxChunkSize=%d", ErrLimitExceeded, m.ChunkSize, cfg.MaxChunkSize)
	}

	for i, spec := range m.Chunks {
		if cfg.MaxChunkSize > 0 && spec.Length > cfg.MaxChunkSize {
			return fmt.Errorf("%w: chunk %d length %d exceeds MaxChunkSize=%d", ErrLimitExceeded, i, spec.Length, cfg.MaxChunkSize)
		}
		if spec.Index != i {
			return fmt.Errorf("%w: array position %d declares index %d", ErrChunkCoverage, i, spec.Index)
		}
	}

	previousLengthSum := 0
	lastIndex := len(m.Chunks) - 1
	for i, spec := range m.Chunks {
		if spec.Length < 0 {
			return fmt.Errorf("%w: chunk %d has negative length %d", ErrChunkLength, i, spec.Length)
		}

		if i != lastIndex {
			if spec.Length != m.ChunkSize {
				return fmt.Errorf("%w: chunk %d length %d does not equal fixed chunk size %d", ErrChunkLength, i, spec.Length, m.ChunkSize)
			}
			previousLengthSum += spec.Length
			continue
		}

		expectedLastLength := m.FileSize - previousLengthSum
		if spec.Length != expectedLastLength {
			return fmt.Errorf(
				"%w: last chunk %d length %d does not equal file size minus previous lengths %d",
				ErrChunkLength, i, spec.Length, expectedLastLength,
			)
		}
		previousLengthSum += spec.Length
	}

	if previousLengthSum != m.FileSize {
		return fmt.Errorf("%w: declared chunk lengths sum to %d but file size is %d", ErrChunkLength, previousLengthSum, m.FileSize)
	}
	return nil
}

func verifyChunk(m Manifest, index int, payload []byte) error {
	if index < 0 || index >= len(m.Chunks) {
		return fmt.Errorf("%w: chunk index %d is not present in the manifest", ErrChunkCoverage, index)
	}

	spec := m.Chunks[index]
	if len(payload) != spec.Length {
		return fmt.Errorf("%w: chunk %d payload length %d does not match declared length %d", ErrChunkLength, index, len(payload), spec.Length)
	}

	actualDigest := digestSHA256Hex(payload)
	if actualDigest != spec.Digest {
		return fmt.Errorf("%w: chunk %d digest %s does not match declared digest %s", ErrChunkDigest, index, actualDigest, spec.Digest)
	}
	return nil
}

func deriveRootDigest(specs []ChunkSpec) string {
	var joined strings.Builder
	joined.Grow(len(specs) * 64)
	for _, spec := range specs {
		joined.WriteString(spec.Digest)
	}
	return digestSHA256Hex([]byte(joined.String()))
}

func concatenateChunks(chunks [][]byte) []byte {
	totalLength := 0
	for _, chunk := range chunks {
		totalLength += len(chunk)
	}

	assembled := make([]byte, 0, totalLength)
	for _, chunk := range chunks {
		assembled = append(assembled, chunk...)
	}
	return assembled
}

func expectedChunkCount(fileSize, chunkSize int) int {
	if fileSize <= 0 {
		return 0
	}
	return (fileSize-1)/chunkSize + 1
}

func digestSHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func isLowerHexDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func isJSONNull(raw json.RawMessage) bool {
	return string(bytes.TrimSpace(raw)) == "null"
}

func validateSnapshot(snapshot snapshotData) error {
	if snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, snapshot.Version)
	}
	if snapshot.Stats.Parsed < 0 || snapshot.Stats.Accepted < 0 || snapshot.Stats.Rejected < 0 || snapshot.Stats.Fetches < 0 {
		return fmt.Errorf("%w: snapshot statistics contain negative values", ErrBadSnapshot)
	}
	if snapshot.Bound {
		if !isLowerHexDigest(snapshot.RootDigest) || snapshot.Signature == "" {
			return fmt.Errorf("%w: snapshot binding is invalid", ErrBadSnapshot)
		}
	} else if snapshot.RootDigest != "" || snapshot.Signature != "" {
		return fmt.Errorf("%w: unbound snapshot contains binding data", ErrBadSnapshot)
	}
	return nil
}
