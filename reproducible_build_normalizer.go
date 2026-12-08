package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
)

const (
	snapshotFormat  = "gsb/batch66-go-safety-vuln-10/reproducible-build-normalizer"
	snapshotVersion = 1

	unixDirectoryTypeMask = uint32(0o170000)
	unixDirectoryMode     = uint32(0o040000)
	goDirectoryModeBit    = uint32(1 << 31)
)

// Errors reported while normalizing build entries and comparing the resulting
// artifact digest with the declared one.
var (
	ErrInvalidEntry    = errors.New("invalid build entry")
	ErrPathOutsideRoot = errors.New("entry path outside the build root")
	ErrPathTooLong     = errors.New("entry path too long")
	ErrDuplicatePath   = errors.New("duplicate entry path")
	ErrTimeOutOfRange  = errors.New("entry time outside the allowed range")
	ErrModeNotAllowed  = errors.New("entry mode keeps no allowed permission bits")
	ErrLimitExceeded   = errors.New("normalizer limit exceeded")
	ErrDigestMismatch  = errors.New("artifact digest mismatch")
	ErrBadSnapshot     = errors.New("malformed normalizer snapshot")
)

// NormalizeConfig carries the registration values that every entry is
// normalized to, together with the hard bounds. Non-positive bounds mean no
// bound.
type NormalizeConfig struct {
	BuildRoot     string
	OwnerUID      int
	GroupGID      int
	AllowedModes  []uint32
	TimeBaseline  int64
	MaxTimeSkew   int64
	MaxEntries    int
	MaxPathLength int
}

// Entry is one raw build entry as read from the input tree.
type Entry struct {
	Path    string
	Size    int64
	Mode    uint32
	UID     int
	GID     int
	MTime   int64
	Symlink bool
	Digest  string
}

// NormalizedEntry is one entry after time, path, owner and permission
// normalization.
type NormalizedEntry struct {
	Path   string
	Size   int64
	Mode   uint32
	UID    int
	GID    int
	MTime  int64
	Digest string
}

// NormalizeResult is the sorted normalized tree and its artifact digest.
type NormalizeResult struct {
	Entries []NormalizedEntry
	Count   int
	Digest  string
}

// EntryDecl is the declared content digest of one entry.
type EntryDecl struct {
	Path   string
	Digest string
}

// Declaration carries the declared per-entry digests and the declared artifact
// digest.
type Declaration struct {
	RootDigest string
	Entries    []EntryDecl
}

// Mismatch identifies the first entry whose normalized digest differs from the
// declaration. An empty Path means the artifact digest itself differs.
type Mismatch struct {
	Path     string
	Expected string
	Actual   string
}

// NormalizeStats reports counters kept by the normalizer.
type NormalizeStats struct {
	Normalized int
	Rejected   int
	Mismatches int
}

type snapshotState struct {
	Format     string          `json:"format"`
	Version    int             `json:"version"`
	Config     NormalizeConfig `json:"config"`
	Stats      NormalizeStats  `json:"stats"`
	LastCount  int             `json:"last_count"`
	LastDigest string          `json:"last_digest"`
}

// ReproducibleBuildNormalizer rewrites build entries to registered values,
// sorts them into a fixed order and binds the result to a declared artifact
// digest.
type ReproducibleBuildNormalizer struct {
	cfg       NormalizeConfig
	mu        sync.Mutex
	stats     NormalizeStats
	lastCount int
	lastHash  string
}

// NewReproducibleBuildNormalizer builds an empty normalizer with the given
// registration values and bounds.
func NewReproducibleBuildNormalizer(cfg NormalizeConfig) *ReproducibleBuildNormalizer {
	return &ReproducibleBuildNormalizer{cfg: cloneNormalizeConfig(cfg)}
}

// Config returns the registration values and bounds the normalizer was built
// with.
func (n *ReproducibleBuildNormalizer) Config() NormalizeConfig {
	n.mu.Lock()
	defer n.mu.Unlock()
	return cloneNormalizeConfig(n.cfg)
}

// NormalizePath strips the build root prefix and returns the relative path.
func (n *ReproducibleBuildNormalizer) NormalizePath(path string) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return normalizePath(n.cfg.BuildRoot, path)
}

// NormalizeTime maps an entry timestamp to the registered baseline or rejects
// it when the offset is out of range.
func (n *ReproducibleBuildNormalizer) NormalizeTime(mtime int64) (int64, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return normalizeTime(n.cfg.TimeBaseline, n.cfg.MaxTimeSkew, mtime)
}

// NormalizeMode keeps only the registered permission bits.
func (n *ReproducibleBuildNormalizer) NormalizeMode(mode uint32) (uint32, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return normalizeMode(n.cfg.AllowedModes, mode)
}

// NormalizeEntry rewrites one entry to the registered owner, group, time and
// permission values.
func (n *ReproducibleBuildNormalizer) NormalizeEntry(e Entry) (NormalizedEntry, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.normalizeEntryLocked(e)
}

// Normalize rewrites, sorts and digests a whole entry set.
func (n *ReproducibleBuildNormalizer) Normalize(entries []Entry) (NormalizeResult, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	result, err := n.normalizeLocked(entries)
	if err != nil {
		n.stats.Rejected++
		return NormalizeResult{}, err
	}

	n.stats.Normalized += result.Count
	n.lastCount = result.Count
	n.lastHash = result.Digest
	return result, nil
}

// ArtifactDigest returns the artifact digest of a normalized entry set.
func (n *ReproducibleBuildNormalizer) ArtifactDigest(entries []Entry) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	result, err := n.normalizeLocked(entries)
	if err != nil {
		return "", err
	}
	return result.Digest, nil
}

// Check compares the normalized entry set with the declaration and reports the
// first differing entry.
func (n *ReproducibleBuildNormalizer) Check(entries []Entry, decl Declaration) (Mismatch, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	result, err := n.normalizeLocked(entries)
	if err != nil {
		n.stats.Rejected++
		return Mismatch{}, err
	}

	actualByPath := make(map[string]NormalizedEntry, len(result.Entries))
	for _, entry := range result.Entries {
		actualByPath[entry.Path] = entry
	}

	declaredByPath := make(map[string]EntryDecl, len(decl.Entries))
	for _, declared := range decl.Entries {
		if previous, exists := declaredByPath[declared.Path]; exists && previous.Digest != declared.Digest {
			n.stats.Mismatches++
			actualDigest := ""
			if actual, ok := actualByPath[declared.Path]; ok {
				actualDigest = actual.Digest
			}
			return Mismatch{
				Path:     declared.Path,
				Expected: declared.Digest,
				Actual:   actualDigest,
			}, ErrDigestMismatch
		}
		declaredByPath[declared.Path] = declared
	}

	for _, actual := range result.Entries {
		declared, exists := declaredByPath[actual.Path]
		if !exists || declared.Digest != actual.Digest {
			n.stats.Mismatches++
			expected := ""
			if exists {
				expected = declared.Digest
			}
			return Mismatch{
				Path:     actual.Path,
				Expected: expected,
				Actual:   actual.Digest,
			}, ErrDigestMismatch
		}
	}

	var extra []EntryDecl
	for _, declared := range decl.Entries {
		if _, exists := actualByPath[declared.Path]; !exists {
			extra = append(extra, declared)
		}
	}
	sort.Slice(extra, func(i, j int) bool {
		return extra[i].Path < extra[j].Path
	})
	if len(extra) > 0 {
		first := extra[0]
		n.stats.Mismatches++
		return Mismatch{
			Path:     first.Path,
			Expected: first.Digest,
			Actual:   "",
		}, ErrDigestMismatch
	}

	if decl.RootDigest != result.Digest {
		n.stats.Mismatches++
		return Mismatch{
			Path:     "",
			Expected: decl.RootDigest,
			Actual:   result.Digest,
		}, ErrDigestMismatch
	}

	return Mismatch{}, nil
}

// Stats reports normalize, reject and mismatch counters.
func (n *ReproducibleBuildNormalizer) Stats() NormalizeStats {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.stats
}

// Snapshot exports the registration values, bounds, counters and the last
// successful digest.
func (n *ReproducibleBuildNormalizer) Snapshot() ([]byte, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	snapshot := snapshotState{
		Format:     snapshotFormat,
		Version:    snapshotVersion,
		Config:     cloneNormalizeConfig(n.cfg),
		Stats:      n.stats,
		LastCount:  n.lastCount,
		LastDigest: n.lastHash,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the normalizer state from a snapshot produced by Snapshot.
// A malformed snapshot leaves the current state unchanged.
func (n *ReproducibleBuildNormalizer) Restore(data []byte) error {
	var snapshot snapshotState
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot format or version", ErrBadSnapshot)
	}
	if snapshot.Stats.Normalized < 0 || snapshot.Stats.Rejected < 0 || snapshot.Stats.Mismatches < 0 || snapshot.LastCount < 0 {
		return fmt.Errorf("%w: negative snapshot counters", ErrBadSnapshot)
	}
	if snapshot.LastDigest != "" {
		decoded, err := hex.DecodeString(snapshot.LastDigest)
		if err != nil || len(decoded) != sha256.Size {
			return fmt.Errorf("%w: invalid last digest", ErrBadSnapshot)
		}
	}

	config := cloneNormalizeConfig(snapshot.Config)
	n.mu.Lock()
	defer n.mu.Unlock()
	n.cfg = config
	n.stats = snapshot.Stats
	n.lastCount = snapshot.LastCount
	n.lastHash = snapshot.LastDigest
	return nil
}

func (n *ReproducibleBuildNormalizer) normalizeLocked(entries []Entry) (NormalizeResult, error) {
	if n.cfg.MaxEntries > 0 && len(entries) > n.cfg.MaxEntries {
		return NormalizeResult{}, ErrLimitExceeded
	}

	normalized := make([]NormalizedEntry, 0, len(entries))
	seenPaths := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		normalizedEntry, err := n.normalizeEntryLocked(entry)
		if err != nil {
			return NormalizeResult{}, err
		}
		if _, exists := seenPaths[normalizedEntry.Path]; exists {
			return NormalizeResult{}, ErrDuplicatePath
		}
		seenPaths[normalizedEntry.Path] = struct{}{}
		normalized = append(normalized, normalizedEntry)
	}

	sort.Slice(normalized, func(i, j int) bool {
		return normalized[i].Path < normalized[j].Path
	})

	return NormalizeResult{
		Entries: normalized,
		Count:   len(normalized),
		Digest:  digestNormalizedEntries(normalized),
	}, nil
}

func (n *ReproducibleBuildNormalizer) normalizeEntryLocked(entry Entry) (NormalizedEntry, error) {
	relativePath, err := normalizePath(n.cfg.BuildRoot, entry.Path)
	if err != nil {
		return NormalizedEntry{}, err
	}
	if n.cfg.MaxPathLength > 0 && len(relativePath) > n.cfg.MaxPathLength {
		return NormalizedEntry{}, ErrPathTooLong
	}

	normalizedTime, err := normalizeTime(n.cfg.TimeBaseline, n.cfg.MaxTimeSkew, entry.MTime)
	if err != nil {
		return NormalizedEntry{}, err
	}

	normalizedMode, err := normalizeMode(n.cfg.AllowedModes, entry.Mode)
	if err != nil {
		return NormalizedEntry{}, err
	}

	return NormalizedEntry{
		Path:   relativePath,
		Size:   normalizedEntrySize(entry),
		Mode:   normalizedMode,
		UID:    n.cfg.OwnerUID,
		GID:    n.cfg.GroupGID,
		MTime:  normalizedTime,
		Digest: entry.Digest,
	}, nil
}

func normalizePath(buildRoot, rawPath string) (string, error) {
	root := cleanBuildRoot(buildRoot)
	relativePath, ok := stripBuildRootPrefix(root, rawPath)
	if !ok {
		return "", ErrPathOutsideRoot
	}
	if err := validateRelativePath(relativePath); err != nil {
		return "", err
	}
	return relativePath, nil
}

func cleanBuildRoot(buildRoot string) string {
	if buildRoot == "" {
		return ""
	}
	return path.Clean(buildRoot)
}

func stripBuildRootPrefix(root, rawPath string) (string, bool) {
	if root == "" || rawPath == "" {
		return "", false
	}
	if root == "/" {
		if !strings.HasPrefix(rawPath, "/") {
			return "", false
		}
		return rawPath[1:], true
	}
	if rawPath == root {
		return "", true
	}
	boundaryPrefix := root + "/"
	if strings.HasPrefix(rawPath, boundaryPrefix) {
		return strings.TrimPrefix(rawPath, boundaryPrefix), true
	}
	return "", false
}

func validateRelativePath(relativePath string) error {
	if relativePath == "" || strings.HasPrefix(relativePath, "/") {
		return ErrPathOutsideRoot
	}
	for _, segment := range strings.Split(relativePath, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return ErrPathOutsideRoot
		}
	}
	return nil
}

func normalizeTime(baseline, maxSkew, mtime int64) (int64, error) {
	if maxSkew > 0 {
		var offset uint64
		if mtime >= baseline {
			offset = uint64(mtime) - uint64(baseline)
		} else {
			offset = uint64(baseline) - uint64(mtime)
		}
		if offset > uint64(maxSkew) {
			return 0, ErrTimeOutOfRange
		}
	}
	return baseline, nil
}

func normalizeMode(allowedModes []uint32, mode uint32) (uint32, error) {
	if len(allowedModes) == 0 {
		return 0, ErrModeNotAllowed
	}

	var allowedMask uint32
	for _, allowedMode := range allowedModes {
		allowedMask |= allowedMode
	}
	normalizedMode := mode & allowedMask
	if normalizedMode == 0 {
		return 0, ErrModeNotAllowed
	}
	return normalizedMode, nil
}

func normalizedEntrySize(entry Entry) int64 {
	if !entry.Symlink && isDirectoryMode(entry.Mode) {
		return 0
	}
	return entry.Size
}

func isDirectoryMode(mode uint32) bool {
	return mode&unixDirectoryTypeMask == unixDirectoryMode || mode&goDirectoryModeBit != 0
}

func cloneNormalizeConfig(config NormalizeConfig) NormalizeConfig {
	if config.AllowedModes != nil {
		config.AllowedModes = append([]uint32(nil), config.AllowedModes...)
	}
	return config
}

func digestNormalizedEntries(entries []NormalizedEntry) string {
	hasher := sha256.New()
	writeBytes := func(value []byte) {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(value)))
		_, _ = hasher.Write(length[:])
		_, _ = hasher.Write(value)
	}
	writeUint64 := func(value uint64) {
		var encoded [8]byte
		binary.BigEndian.PutUint64(encoded[:], value)
		_, _ = hasher.Write(encoded[:])
	}
	writeInt64 := func(value int64) {
		writeUint64(uint64(value))
	}
	writeString := func(value string) {
		writeBytes([]byte(value))
	}

	_, _ = hasher.Write([]byte("gsb/batch66-go-safety-vuln-10/reproducible-build-normalizer/v1\n"))
	writeUint64(uint64(len(entries)))
	for _, entry := range entries {
		writeString(entry.Path)
		writeInt64(entry.Size)
		writeUint64(uint64(entry.Mode))
		writeInt64(int64(entry.UID))
		writeInt64(int64(entry.GID))
		writeInt64(entry.MTime)
		writeString(entry.Digest)
	}
	return hex.EncodeToString(hasher.Sum(nil))
}
