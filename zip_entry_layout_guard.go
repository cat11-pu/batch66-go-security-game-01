package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
)

// Errors reported while inspecting archive layout records.
var (
	ErrInvalidConfig   = errors.New("invalid layout guard configuration")
	ErrBadArchive      = errors.New("malformed archive geometry")
	ErrEntryMismatch   = errors.New("central directory and local header disagree")
	ErrEntryOutOfRange = errors.New("entry data range outside the archive")
	ErrEntryOverlap    = errors.New("entry data ranges overlap")
	ErrUnsafeName      = errors.New("unsafe entry name")
	ErrDuplicateName   = errors.New("duplicate entry name")
	ErrBudgetExceeded  = errors.New("unpack budget exceeded")
	ErrBadSnapshot     = errors.New("malformed layout guard snapshot")
)

const (
	snapshotFormat  = "gsb.zip-entry-layout-guard.v1"
	snapshotVersion = 1
)

// ZipGuardConfig carries the bounds on entry count, per-entry and total
// unpacked length and the unpack ratio.
type ZipGuardConfig struct {
	MaxEntries           int
	MaxEntryUncompressed int64
	MaxTotalUncompressed int64
	MaxTotalRatio        float64
	MaxNameSegments      int
}

// CentralRecord is one entry as declared by the central directory.
type CentralRecord struct {
	Name             string
	Method           uint16
	Flags            uint16
	HeaderOffset     int64
	CompressedSize   int64
	UncompressedSize int64
}

// LocalRecord is one local file header record.
type LocalRecord struct {
	Name           string
	Method         uint16
	Flags          uint16
	HeaderOffset   int64
	DataOffset     int64
	CompressedSize int64
}

// ArchiveImage is the layout view handed to the guard before any content is
// written out.
type ArchiveImage struct {
	FileSize      int64
	CentralOffset int64
	Central       []CentralRecord
	Locals        []LocalRecord
}

// EntryPlan is one accepted entry and the byte range that may be written.
type EntryPlan struct {
	Name             string
	DataOffset       int64
	CompressedSize   int64
	UncompressedSize int64
}

// LayoutReport summarizes one accepted archive layout.
type LayoutReport struct {
	Entries           int
	TotalCompressed   int64
	TotalUncompressed int64
	Ratio             float64
	Overlaps          int
	Names             []string
}

// GuardStats reports inspection counters.
type GuardStats struct {
	Inspected         int
	Accepted          int
	Rejected          int
	EntriesAccepted   int
	OverlapRejections int
	BudgetRejections  int
}

// ZipEntryLayoutGuard validates archive layout records before any entry
// content is written.
type ZipEntryLayoutGuard struct {
	cfg   ZipGuardConfig
	mu    sync.Mutex
	plan  []EntryPlan
	stats GuardStats
}

// NewZipEntryLayoutGuard builds an empty guard with the given bounds.
func NewZipEntryLayoutGuard(cfg ZipGuardConfig) *ZipEntryLayoutGuard {
	return &ZipEntryLayoutGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *ZipEntryLayoutGuard) Config() ZipGuardConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Inspect validates the whole archive image and, on success, replaces the
// entry plan and returns the layout report.
func (g *ZipEntryLayoutGuard) Inspect(img ArchiveImage) (LayoutReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.stats.Inspected++

	if !validConfig(g.cfg) {
		g.stats.Rejected++
		return LayoutReport{}, ErrInvalidConfig
	}
	if err := validateArchiveGeometry(g.cfg, img); err != nil {
		g.stats.Rejected++
		return LayoutReport{}, err
	}

	matched, err := matchEntries(img)
	if err != nil {
		g.stats.Rejected++
		return LayoutReport{}, err
	}

	ranges, err := dataRanges(img, matched)
	if err != nil {
		g.stats.Rejected++
		return LayoutReport{}, err
	}

	overlaps := findOverlaps(matched, ranges)
	if overlaps.count > 0 {
		g.stats.Rejected++
		g.stats.OverlapRejections++
		return LayoutReport{}, overlaps.err()
	}

	names, err := validateEntryNames(g.cfg, matched)
	if err != nil {
		g.stats.Rejected++
		return LayoutReport{}, err
	}

	totals, err := checkUnpackBudget(g.cfg, matched)
	if err != nil {
		g.stats.Rejected++
		g.stats.BudgetRejections++
		return LayoutReport{}, err
	}

	plan := make([]EntryPlan, 0, len(matched))
	for _, entry := range matched {
		plan = append(plan, EntryPlan{
			Name:             entry.central.Name,
			DataOffset:       entry.local.DataOffset,
			CompressedSize:   entry.central.CompressedSize,
			UncompressedSize: entry.central.UncompressedSize,
		})
	}

	g.plan = plan
	g.stats.Accepted++
	g.stats.EntriesAccepted += len(plan)

	return LayoutReport{
		Entries:           len(matched),
		TotalCompressed:   totals.compressed,
		TotalUncompressed: totals.uncompressed,
		Ratio:             totals.ratio,
		Overlaps:          overlaps.count,
		Names:             append([]string(nil), names...),
	}, nil
}

// CheckName validates one entry name against the configured segment bound.
func (g *ZipEntryLayoutGuard) CheckName(name string) error {
	g.mu.Lock()
	cfg := g.cfg
	g.mu.Unlock()
	return validateEntryName(cfg, name)
}

// CheckConsistency matches every central record with its local header and
// returns the entry names in central directory order.
func (g *ZipEntryLayoutGuard) CheckConsistency(img ArchiveImage) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(g.cfg) {
		return nil, ErrInvalidConfig
	}
	if err := validateArchiveGeometry(g.cfg, img); err != nil {
		return nil, err
	}
	matched, err := matchEntries(img)
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(matched))
	for _, entry := range matched {
		names = append(names, entry.central.Name)
	}
	return names, nil
}

// CheckOverlaps counts overlapping entry data ranges.
func (g *ZipEntryLayoutGuard) CheckOverlaps(img ArchiveImage) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(g.cfg) {
		return 0, ErrInvalidConfig
	}
	if err := validateArchiveGeometry(g.cfg, img); err != nil {
		return 0, err
	}
	matched, err := matchEntries(img)
	if err != nil {
		return 0, err
	}
	ranges, err := dataRanges(img, matched)
	if err != nil {
		return 0, err
	}

	overlaps := findOverlaps(matched, ranges)
	if overlaps.count > 0 {
		return overlaps.count, overlaps.err()
	}
	return 0, nil
}

// CheckBudget validates per-entry, total and ratio unpack bounds.
func (g *ZipEntryLayoutGuard) CheckBudget(img ArchiveImage) (LayoutReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(g.cfg) {
		return LayoutReport{}, ErrInvalidConfig
	}
	if err := validateArchiveGeometry(g.cfg, img); err != nil {
		return LayoutReport{}, err
	}
	matched, err := matchEntries(img)
	if err != nil {
		return LayoutReport{}, err
	}
	ranges, err := dataRanges(img, matched)
	if err != nil {
		return LayoutReport{}, err
	}
	totals, err := checkUnpackBudget(g.cfg, matched)
	if err != nil {
		return LayoutReport{}, err
	}

	overlaps := findOverlaps(matched, ranges)
	names := make([]string, 0, len(matched))
	for _, entry := range matched {
		names = append(names, entry.central.Name)
	}
	return LayoutReport{
		Entries:           len(matched),
		TotalCompressed:   totals.compressed,
		TotalUncompressed: totals.uncompressed,
		Ratio:             totals.ratio,
		Overlaps:          overlaps.count,
		Names:             names,
	}, nil
}

// Plan returns the entry plan produced by the last accepted archive.
func (g *ZipEntryLayoutGuard) Plan() []EntryPlan {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.plan == nil {
		return nil
	}
	return append([]EntryPlan(nil), g.plan...)
}

// Stats reports inspection counters.
func (g *ZipEntryLayoutGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

type layoutSnapshot struct {
	Format  string         `json:"format"`
	Version int            `json:"version"`
	Config  ZipGuardConfig `json:"config"`
	Plan    []EntryPlan    `json:"plan"`
	Stats   GuardStats     `json:"stats"`
}

// Snapshot exports the entry plan and counters.
func (g *ZipEntryLayoutGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	plan := append([]EntryPlan(nil), g.plan...)
	if g.plan == nil {
		plan = nil
	}
	return json.Marshal(layoutSnapshot{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Config:  g.cfg,
		Plan:    plan,
		Stats:   g.stats,
	})
}

// Restore replaces the whole guard state from a snapshot.
func (g *ZipEntryLayoutGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot layoutSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion ||
		!validConfig(snapshot.Config) || !validSnapshotState(snapshot.Config, snapshot.Plan, snapshot.Stats) {
		return ErrBadSnapshot
	}

	plan := append([]EntryPlan(nil), snapshot.Plan...)
	if snapshot.Plan == nil {
		plan = nil
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snapshot.Config
	g.plan = plan
	g.stats = snapshot.Stats
	return nil
}

type matchedEntry struct {
	central CentralRecord
	local   LocalRecord
}

type dataRange struct {
	start  int64
	length int64
	end    int64
}

type overlapPair struct {
	firstIndex  int
	secondIndex int
	firstName   string
	secondName  string
	firstStart  int64
	firstEnd    int64
	secondStart int64
	secondEnd   int64
}

type overlapResult struct {
	count int
	pairs []overlapPair
}

func (o overlapResult) err() error {
	const maxDetailedPairs = 8

	var b strings.Builder
	fmt.Fprintf(&b, "%d overlapping pair(s)", o.count)
	for i, pair := range o.pairs {
		if i == maxDetailedPairs {
			fmt.Fprintf(&b, "; %d more", o.count-maxDetailedPairs)
			break
		}
		fmt.Fprintf(&b, "; central %d %q [%d,%d) overlaps central %d %q [%d,%d)", pair.firstIndex, pair.firstName, pair.firstStart, pair.firstEnd, pair.secondIndex, pair.secondName, pair.secondStart, pair.secondEnd)
	}
	return fmt.Errorf("%w: %s", ErrEntryOverlap, b.String())
}

func validConfig(cfg ZipGuardConfig) bool {
	return cfg.MaxEntries > 0 &&
		cfg.MaxEntryUncompressed > 0 &&
		cfg.MaxTotalUncompressed > 0 &&
		cfg.MaxNameSegments > 0 &&
		!math.IsNaN(cfg.MaxTotalRatio) &&
		cfg.MaxTotalRatio >= 1
}

func validateArchiveGeometry(cfg ZipGuardConfig, img ArchiveImage) error {
	if img.FileSize <= 0 {
		return fmt.Errorf("%w: file size %d is not positive", ErrBadArchive, img.FileSize)
	}
	if img.CentralOffset < 0 || img.CentralOffset >= img.FileSize {
		return fmt.Errorf("%w: central directory offset %d is outside file of size %d", ErrBadArchive, img.CentralOffset, img.FileSize)
	}
	count := len(img.Central)
	if count < 1 || count > cfg.MaxEntries {
		return fmt.Errorf("%w: central directory has %d entries, allowed range is 1..%d", ErrBadArchive, count, cfg.MaxEntries)
	}
	return nil
}

func matchEntries(img ArchiveImage) ([]matchedEntry, error) {
	localsByOffset := make(map[int64][]int, len(img.Locals))
	for i, local := range img.Locals {
		localsByOffset[local.HeaderOffset] = append(localsByOffset[local.HeaderOffset], i)
	}

	matched := make([]matchedEntry, 0, len(img.Central))
	for i, central := range img.Central {
		indexes := localsByOffset[central.HeaderOffset]
		if len(indexes) == 0 {
			return nil, fmt.Errorf("%w: central entry %q at index %d has no local header at offset %d", ErrEntryMismatch, central.Name, i, central.HeaderOffset)
		}
		if len(indexes) > 1 {
			return nil, fmt.Errorf("%w: central entry %q at index %d has %d local headers at offset %d", ErrEntryMismatch, central.Name, i, len(indexes), central.HeaderOffset)
		}

		local := img.Locals[indexes[0]]
		localName := local.Name
		if localName == "" {
			localName = central.Name
		}
		if localName != central.Name {
			return nil, fmt.Errorf("%w: central entry %q at index %d has local name %q", ErrEntryMismatch, central.Name, i, localName)
		}
		if local.Method != central.Method {
			return nil, fmt.Errorf("%w: central entry %q at index %d has method %d, local method %d", ErrEntryMismatch, central.Name, i, central.Method, local.Method)
		}
		if local.Flags != central.Flags {
			return nil, fmt.Errorf("%w: central entry %q at index %d has flags %#x, local flags %#x", ErrEntryMismatch, central.Name, i, central.Flags, local.Flags)
		}

		matched = append(matched, matchedEntry{central: central, local: local})
	}
	return matched, nil
}

func dataRanges(img ArchiveImage, matched []matchedEntry) ([]dataRange, error) {
	ranges := make([]dataRange, 0, len(matched))
	for i, entry := range matched {
		start := entry.local.DataOffset
		length := entry.central.CompressedSize

		if start < 0 {
			return nil, fmt.Errorf("%w: entry %q at index %d has negative data offset %d", ErrEntryOutOfRange, entry.central.Name, i, start)
		}
		if length < 0 {
			return nil, fmt.Errorf("%w: entry %q at index %d has negative compressed length %d", ErrEntryOutOfRange, entry.central.Name, i, length)
		}
		if length > img.FileSize {
			return nil, fmt.Errorf("%w: entry %q at index %d has compressed length %d greater than file size %d", ErrEntryOutOfRange, entry.central.Name, i, length, img.FileSize)
		}
		if start > img.FileSize-length {
			return nil, fmt.Errorf("%w: entry %q at index %d range [%d,%d) exceeds file size %d", ErrEntryOutOfRange, entry.central.Name, i, start, start+length, img.FileSize)
		}

		ranges = append(ranges, dataRange{start: start, length: length, end: start + length})
	}
	return ranges, nil
}

func findOverlaps(matched []matchedEntry, ranges []dataRange) overlapResult {
	result := overlapResult{}
	for i := 0; i < len(ranges); i++ {
		if ranges[i].length == 0 {
			continue
		}
		for j := i + 1; j < len(ranges); j++ {
			if ranges[j].length == 0 {
				continue
			}
			if ranges[i].start < ranges[j].end && ranges[j].start < ranges[i].end {
				result.count++
				result.pairs = append(result.pairs, overlapPair{
					firstIndex:  i,
					secondIndex: j,
					firstName:   matched[i].central.Name,
					secondName:  matched[j].central.Name,
					firstStart:  ranges[i].start,
					firstEnd:    ranges[i].end,
					secondStart: ranges[j].start,
					secondEnd:   ranges[j].end,
				})
			}
		}
	}
	return result
}

func validateEntryNames(cfg ZipGuardConfig, matched []matchedEntry) ([]string, error) {
	names := make([]string, 0, len(matched))
	seen := make(map[string]int, len(matched))
	for i, entry := range matched {
		name := entry.central.Name
		if err := validateEntryName(cfg, name); err != nil {
			return nil, fmt.Errorf("%w (central index %d)", err, i)
		}
		if first, exists := seen[name]; exists {
			return nil, fmt.Errorf("%w: %q appears at central indexes %d and %d", ErrDuplicateName, name, first, i)
		}
		seen[name] = i
		names = append(names, name)
	}
	return names, nil
}

func validateEntryName(cfg ZipGuardConfig, name string) error {
	if name == "" {
		return fmt.Errorf("%w: %q is empty", ErrUnsafeName, name)
	}
	if strings.Contains(name, "\\") {
		return fmt.Errorf("%w: %q contains a backslash", ErrUnsafeName, name)
	}
	if name[0] == '/' {
		return fmt.Errorf("%w: %q starts with a slash", ErrUnsafeName, name)
	}
	if hasDrivePrefix(name) {
		return fmt.Errorf("%w: %q has a drive prefix", ErrUnsafeName, name)
	}

	segments := strings.Split(name, "/")
	if len(segments) > cfg.MaxNameSegments {
		return fmt.Errorf("%w: %q has %d segments, limit is %d", ErrUnsafeName, name, len(segments), cfg.MaxNameSegments)
	}
	for _, segment := range segments {
		switch segment {
		case "":
			return fmt.Errorf("%w: %q contains an empty segment", ErrUnsafeName, name)
		case ".":
			return fmt.Errorf("%w: %q contains a current-directory segment", ErrUnsafeName, name)
		case "..":
			return fmt.Errorf("%w: %q contains a parent-directory segment", ErrUnsafeName, name)
		}
	}
	return nil
}

func hasDrivePrefix(name string) bool {
	if len(name) < 2 || name[1] != ':' {
		return false
	}
	c := name[0]
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

type budgetTotals struct {
	compressed   int64
	uncompressed int64
	ratio        float64
}

func checkUnpackBudget(cfg ZipGuardConfig, matched []matchedEntry) (budgetTotals, error) {
	var totals budgetTotals
	for i, entry := range matched {
		compressed := entry.central.CompressedSize
		uncompressed := entry.central.UncompressedSize

		if compressed < 0 {
			return budgetTotals{}, fmt.Errorf("%w: entry %q at index %d has negative compressed length %d", ErrBudgetExceeded, entry.central.Name, i, compressed)
		}
		if uncompressed < 0 {
			return budgetTotals{}, fmt.Errorf("%w: entry %q at index %d has negative uncompressed length %d", ErrBudgetExceeded, entry.central.Name, i, uncompressed)
		}
		if uncompressed > cfg.MaxEntryUncompressed {
			return budgetTotals{}, fmt.Errorf("%w: entry %q at index %d needs %d uncompressed bytes, per-entry limit is %d", ErrBudgetExceeded, entry.central.Name, i, uncompressed, cfg.MaxEntryUncompressed)
		}
		if uncompressed > cfg.MaxTotalUncompressed-totals.uncompressed {
			return budgetTotals{}, fmt.Errorf("%w: entry %q at index %d raises total uncompressed length above limit %d", ErrBudgetExceeded, entry.central.Name, i, cfg.MaxTotalUncompressed)
		}
		if compressed > math.MaxInt64-totals.compressed {
			return budgetTotals{}, fmt.Errorf("%w: total compressed length overflows at entry %q (index %d)", ErrBudgetExceeded, entry.central.Name, i)
		}

		totals.uncompressed += uncompressed
		totals.compressed += compressed
	}

	switch {
	case totals.compressed == 0 && totals.uncompressed > 0:
		return budgetTotals{}, fmt.Errorf("%w: total compressed length is zero while total uncompressed length is %d", ErrBudgetExceeded, totals.uncompressed)
	case totals.compressed == 0:
		totals.ratio = 0
	default:
		totals.ratio = float64(totals.uncompressed) / float64(totals.compressed)
		if totals.ratio > cfg.MaxTotalRatio {
			last := matched[len(matched)-1].central.Name
			return budgetTotals{}, fmt.Errorf("%w: total ratio %.6g (%d/%d) exceeds limit %.6g after central entry %q", ErrBudgetExceeded, totals.ratio, totals.uncompressed, totals.compressed, cfg.MaxTotalRatio, last)
		}
	}
	return totals, nil
}

func validSnapshotState(cfg ZipGuardConfig, plan []EntryPlan, stats GuardStats) bool {
	if stats.Inspected < 0 || stats.Accepted < 0 || stats.Rejected < 0 ||
		stats.EntriesAccepted < 0 || stats.OverlapRejections < 0 || stats.BudgetRejections < 0 {
		return false
	}
	if stats.Accepted > stats.Inspected || stats.Rejected > stats.Inspected ||
		stats.Accepted > stats.Inspected-stats.Rejected ||
		stats.OverlapRejections > stats.Rejected ||
		stats.BudgetRejections > stats.Rejected {
		return false
	}

	seen := make(map[string]struct{}, len(plan))
	var totalCompressed, totalUncompressed int64
	for _, entry := range plan {
		if err := validateEntryName(cfg, entry.Name); err != nil {
			return false
		}
		if _, exists := seen[entry.Name]; exists {
			return false
		}
		seen[entry.Name] = struct{}{}
		if entry.DataOffset < 0 || entry.CompressedSize < 0 || entry.UncompressedSize < 0 ||
			entry.UncompressedSize > cfg.MaxEntryUncompressed {
			return false
		}
		if entry.CompressedSize > math.MaxInt64-totalCompressed ||
			entry.UncompressedSize > cfg.MaxTotalUncompressed-totalUncompressed {
			return false
		}
		totalCompressed += entry.CompressedSize
		totalUncompressed += entry.UncompressedSize
	}
	if totalCompressed == 0 && totalUncompressed > 0 {
		return false
	}
	if totalCompressed > 0 && float64(totalUncompressed)/float64(totalCompressed) > cfg.MaxTotalRatio {
		return false
	}
	return true
}
