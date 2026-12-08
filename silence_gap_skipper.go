package task

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
)

// Errors reported while loading audio, scanning windows and moving state
// through snapshots.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrNoAudio        = errors.New("no audio loaded")
	ErrBadSnapshot    = errors.New("malformed skipper snapshot")
)

// SilenceConfig carries the window shape, hysteresis thresholds and bounds.
type SilenceConfig struct {
	WindowSize        int
	SilenceThreshold  float64
	ResumeThreshold   float64
	MinSilenceSamples int
	EdgeMargin        int
	MaxWindowsPerScan int
	MaxRemoved        int
}

// SilenceGap is one confirmed silence together with its trimmed interval.
type SilenceGap struct {
	StartSample int
	EndSample   int
	RemovedFrom int
	RemovedTo   int
	Removed     int
}

// ScanReport summarises one Scan call.
type ScanReport struct {
	WindowsScanned   int
	WindowsRemaining int
	GapsConfirmed    int
	Removed          int
	Completed        bool
	Incomplete       bool
}

// SkipStats reports the scan and compression work done so far.
type SkipStats struct {
	Windows      int
	Scanned      int
	Scans        int
	Gaps         int
	RemovedTotal int
	Incomplete   bool
}

const (
	snapshotMagic   = "gsb/batch66-go-game-av-04/silence-gap-skipper"
	snapshotVersion = 1
)

// SilenceGapSkipper owns the loaded audio, the window cursor and the removed
// intervals. Instances are safe for concurrent use.
type SilenceGapSkipper struct {
	cfg SilenceConfig
	mu  sync.Mutex

	loaded      bool
	sampleRate  int
	samples     []float64
	windowCount int
	cursor      int
	scans       int

	candidateActive bool
	candidateStart  int

	gaps         []SilenceGap
	removedTotal int
	incomplete   bool
}

// NewSilenceGapSkipper builds an empty skipper with the given limits.
func NewSilenceGapSkipper(cfg SilenceConfig) *SilenceGapSkipper {
	return &SilenceGapSkipper{cfg: cfg}
}

// Config returns the limits the skipper was built with.
func (s *SilenceGapSkipper) Config() SilenceConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// configValid enforces the registration constraints from rule ①.
func configValid(cfg SilenceConfig) bool {
	return cfg.WindowSize > 0 &&
		cfg.SilenceThreshold < cfg.ResumeThreshold &&
		cfg.MinSilenceSamples >= 0 &&
		cfg.EdgeMargin >= 0 &&
		cfg.MaxWindowsPerScan > 0 &&
		cfg.MaxRemoved > 0
}

// Load replaces the audio under analysis and resets every scan state field.
func (s *SilenceGapSkipper) Load(samples []float64, sampleRate int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if sampleRate <= 0 || len(samples) == 0 || !configValid(s.cfg) {
		return ErrInvalidRequest
	}

	copied := make([]float64, len(samples))
	copy(copied, samples)

	s.loaded = true
	s.sampleRate = sampleRate
	s.samples = copied
	s.windowCount = len(copied) / s.cfg.WindowSize
	s.cursor = 0
	s.scans = 0
	s.candidateActive = false
	s.candidateStart = 0
	s.gaps = nil
	s.removedTotal = 0
	s.incomplete = false
	return nil
}

// windowRMS computes the root-mean-square energy of one full window.
func windowRMS(window []float64) float64 {
	var sumSquares float64
	for _, sample := range window {
		sumSquares += sample * sample
	}
	return math.Sqrt(sumSquares / float64(len(window)))
}

// trimGap records the confirmed segment bounds and derives the middle interval
// that may be removed, applying the minimum-length rule, proportional margin
// shrink and the global removal budget. The caller must hold s.mu.
func (s *SilenceGapSkipper) trimGap(start, end int) SilenceGap {
	gap := SilenceGap{StartSample: start, EndSample: end}
	segmentLength := end - start

	// Rule ⑤: a confirmed segment shorter than the minimum is kept whole.
	if segmentLength < s.cfg.MinSilenceSamples {
		gap.RemovedFrom = start
		gap.RemovedTo = start
		gap.Removed = 0
		return gap
	}

	// Rule ⑥: when both edge margins together exceed the segment, shrink the
	// equal margins proportionally (each to at most half the segment) so the
	// removed length stays non-negative.
	margin := s.cfg.EdgeMargin
	if margin > segmentLength/2 {
		margin = segmentLength / 2
	}

	removedFrom := start + margin
	removedTo := end - margin
	removed := removedTo - removedFrom
	if removed < 0 {
		removed = 0
	}

	// Rule ⑦: the cumulative removal is a hard budget. A segment that would
	// exceed it contributes only the leftover quota, then compression stops.
	if removed > 0 {
		remaining := s.cfg.MaxRemoved - s.removedTotal
		if removed > remaining {
			removed = remaining
			s.incomplete = true
		}
	}

	gap.RemovedFrom = removedFrom
	gap.RemovedTo = removedFrom + removed
	gap.Removed = removed
	if removed > 0 {
		s.removedTotal += removed
	}
	return gap
}

// Scan advances the window cursor by at most MaxWindowsPerScan windows and
// runs the dual-threshold hysteresis state machine over those windows.
func (s *SilenceGapSkipper) Scan() (ScanReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.loaded {
		return ScanReport{}, ErrNoAudio
	}

	s.scans++
	report := ScanReport{WindowsRemaining: s.windowCount - s.cursor}

	// Once the removal budget is exhausted the skipper is terminal: no window
	// is scanned again and no further compression is attempted.
	if s.incomplete {
		report.Incomplete = true
		return report, nil
	}

	stop := s.cursor + s.cfg.MaxWindowsPerScan
	if stop > s.windowCount {
		stop = s.windowCount
	}

	scanned := 0
	confirmed := 0
	removed := 0

scanLoop:
	for windowIndex := s.cursor; windowIndex < stop; windowIndex++ {
		windowStart := windowIndex * s.cfg.WindowSize
		energy := windowRMS(s.samples[windowStart : windowStart+s.cfg.WindowSize])

		scanned++
		s.cursor = windowIndex + 1

		switch {
		case energy <= s.cfg.SilenceThreshold:
			// Rule ③: a quiet window opens or extends a candidate segment.
			if !s.candidateActive {
				s.candidateActive = true
				s.candidateStart = windowStart
			}
		case energy >= s.cfg.ResumeThreshold:
			// Rule ④: a resume window confirms the candidate; the segment ends
			// at the start of this resume window, which stays on the timeline.
			if s.candidateActive {
				gap := s.trimGap(s.candidateStart, windowStart)
				s.gaps = append(s.gaps, gap)
				confirmed++
				removed += gap.Removed
				s.candidateActive = false
				if s.incomplete {
					break scanLoop
				}
			}
		default:
			// The hysteresis band leaves the state unchanged, so a faint
			// noise blip inside a pause never splits one pause into two.
		}
	}

	// Rule ④: a candidate still open when the last full window is consumed is
	// confirmed at the end of the scanned window region.
	if !s.incomplete && s.candidateActive && s.cursor >= s.windowCount {
		end := s.windowCount * s.cfg.WindowSize
		gap := s.trimGap(s.candidateStart, end)
		s.gaps = append(s.gaps, gap)
		confirmed++
		removed += gap.Removed
		s.candidateActive = false
	}

	report.WindowsScanned = scanned
	report.GapsConfirmed = confirmed
	report.Removed = removed
	report.WindowsRemaining = s.windowCount - s.cursor
	report.Incomplete = s.incomplete
	report.Completed = !s.incomplete && s.cursor >= s.windowCount
	return report, nil
}

// Gaps returns a copy of the confirmed interval table so callers cannot mutate
// the skipper's internal state.
func (s *SilenceGapSkipper) Gaps() []SilenceGap {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]SilenceGap(nil), s.gaps...)
}

// Remap maps one original-timeline timestamp onto the compressed timeline.
// The mapping is piecewise linear with flat collapse over removed intervals
// and is therefore monotone non-decreasing.
func (s *SilenceGapSkipper) Remap(timestamp int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.loaded {
		return 0, ErrNoAudio
	}
	if timestamp < 0 || timestamp > len(s.samples) {
		return 0, ErrInvalidRequest
	}

	shifted := 0
	for _, gap := range s.gaps {
		if gap.Removed <= 0 {
			continue
		}
		if timestamp < gap.RemovedFrom {
			return timestamp - shifted, nil
		}
		if timestamp <= gap.RemovedTo {
			// Inside (or at either edge of) a removed interval: collapse to
			// the compressed start of that interval.
			return gap.RemovedFrom - shifted, nil
		}
		shifted += gap.Removed
	}
	return timestamp - shifted, nil
}

// RemovedTotal returns the cumulative removed sample count.
func (s *SilenceGapSkipper) RemovedTotal() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.removedTotal
}

// Duration returns the original audio length in samples.
func (s *SilenceGapSkipper) Duration() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.samples)
}

// Cursor returns the number of windows already scanned.
func (s *SilenceGapSkipper) Cursor() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cursor
}

// Stats reports the window total, scanned count, scan count, gap count,
// cumulative removal and the incomplete flag.
func (s *SilenceGapSkipper) Stats() SkipStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SkipStats{
		Windows:      s.windowCount,
		Scanned:      s.cursor,
		Scans:        s.scans,
		Gaps:         len(s.gaps),
		RemovedTotal: s.removedTotal,
		Incomplete:   s.incomplete,
	}
}

// snapshotPayload is the versioned, self-describing snapshot representation.
type snapshotPayload struct {
	Magic           string        `json:"magic"`
	Version         int           `json:"version"`
	Config          SilenceConfig `json:"config"`
	SampleRate      int           `json:"sample_rate"`
	Samples         []float64     `json:"samples"`
	Cursor          int           `json:"cursor"`
	CandidateActive bool          `json:"candidate_active"`
	CandidateStart  int           `json:"candidate_start"`
	Gaps            []SilenceGap  `json:"gaps"`
	RemovedTotal    int           `json:"removed_total"`
	Scans           int           `json:"scans"`
	Incomplete      bool          `json:"incomplete"`
}

// Snapshot exports the samples, sample rate, window cursor, candidate start,
// confirmed intervals, cumulative removal and incomplete marker.
func (s *SilenceGapSkipper) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.loaded {
		return nil, ErrNoAudio
	}

	payload := snapshotPayload{
		Magic:           snapshotMagic,
		Version:         snapshotVersion,
		Config:          s.cfg,
		SampleRate:      s.sampleRate,
		Samples:         append([]float64(nil), s.samples...),
		Cursor:          s.cursor,
		CandidateActive: s.candidateActive,
		CandidateStart:  s.candidateStart,
		Gaps:            append([]SilenceGap(nil), s.gaps...),
		RemovedTotal:    s.removedTotal,
		Scans:           s.scans,
		Incomplete:      s.incomplete,
	}
	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// validateSnapshot checks that a decoded payload is a recognised snapshot and
// that its bookkeeping is internally consistent.
func validateSnapshot(payload *snapshotPayload) bool {
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return false
	}
	cfg := payload.Config
	if payload.SampleRate <= 0 || len(payload.Samples) == 0 || !configValid(cfg) {
		return false
	}

	windowCount := len(payload.Samples) / cfg.WindowSize
	if payload.Cursor < 0 || payload.Cursor > windowCount || payload.Scans < 0 {
		return false
	}
	if payload.RemovedTotal < 0 || payload.RemovedTotal > cfg.MaxRemoved {
		return false
	}

	windowSpan := windowCount * cfg.WindowSize
	if payload.CandidateActive {
		if payload.CandidateStart < 0 || payload.CandidateStart > windowSpan ||
			payload.CandidateStart%cfg.WindowSize != 0 {
			return false
		}
	}

	removedSum := 0
	previousStart := -1
	for _, gap := range payload.Gaps {
		if gap.StartSample < 0 || gap.EndSample < gap.StartSample {
			return false
		}
		if gap.Removed < 0 || gap.RemovedTo < gap.RemovedFrom {
			return false
		}
		if gap.Removed != gap.RemovedTo-gap.RemovedFrom {
			return false
		}
		if gap.RemovedFrom < gap.StartSample || gap.RemovedTo > gap.EndSample {
			return false
		}
		if gap.StartSample < previousStart {
			return false
		}
		previousStart = gap.StartSample
		removedSum += gap.Removed
	}
	return removedSum == payload.RemovedTotal
}

// Restore replaces the whole skipper state from a snapshot. Empty or
// unrecognised payloads return ErrBadSnapshot and leave the current state
// unchanged.
func (s *SilenceGapSkipper) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if !validateSnapshot(&payload) {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.cfg = payload.Config
	s.sampleRate = payload.SampleRate
	s.samples = append([]float64(nil), payload.Samples...)
	s.windowCount = len(s.samples) / s.cfg.WindowSize
	s.cursor = payload.Cursor
	s.scans = payload.Scans
	s.candidateActive = payload.CandidateActive
	s.candidateStart = payload.CandidateStart
	s.gaps = append([]SilenceGap(nil), payload.Gaps...)
	s.removedTotal = payload.RemovedTotal
	s.incomplete = payload.Incomplete
	s.loaded = true
	return nil
}
