// Package task implements a page level copy-on-write ledger for memory mappings.
package task

import (
	"errors"
	"sort"
	"sync"
)

// PageState is the ownership state of one page inside a mapping.
type PageState int

const (
	// PageShared marks a page whose content still comes from the shared mapping.
	PageShared PageState = iota
	// PagePrivateClean marks a private copy without unsynced writes.
	PagePrivateClean
	// PagePrivateDirty marks a private copy with unsynced writes.
	PagePrivateDirty
)

const (
	minConfigMaxPages = 1
	maxConfigMaxPages = 65536
	minConfigPageSize = 16
	maxConfigPageSize = 1 << 20
)

// LedgerConfig bounds the resources of a single ledger.
type LedgerConfig struct {
	MaxPages        int
	MaxPrivatePages int
	PageSize        int
}

// LedgerStats is the exported counter set of a ledger.
type LedgerStats struct {
	Maps             int
	Reads            int
	Writes           int
	CowAllocs        int
	Syncs            int
	SyncedPages      int
	Munmaps          int
	PrivateAllocated int
	PrivateReleased  int
}

// MappingSnapshot is the portable state of one mapping generation.
type MappingSnapshot struct {
	Name       string
	Generation uint64
	PageCount  int
	Closed     bool
	States     []PageState
	Contents   [][]byte
}

// LedgerSnapshot is the portable state of a whole ledger.
type LedgerSnapshot struct {
	MaxPages      int
	PageSize      int
	PrivatePages  int
	PrivateBudget int
	Stats         LedgerStats
	Mappings      []MappingSnapshot
}

// MappingHandle identifies one registered mapping generation.
type MappingHandle struct {
	name       string
	generation uint64
	pageCount  int
	owner      *MmapCowPageLedger
}

// MmapCowPageLedger tracks page states, private copies, generations and stats.
type MmapCowPageLedger struct {
	mu           sync.Mutex
	cfg          LedgerConfig
	budget       int
	privatePages int
	stats        LedgerStats
	mappings     map[string]*mappingRecord
}

type mappingRecord struct {
	name       string
	generation uint64
	pageCount  int
	closed     bool
	states     []PageState
	contents   [][]byte
}

// Sentinel errors returned by the ledger.
var (
	ErrInvalidConfig         = errors.New("ledger: invalid config")
	ErrInvalidMapping        = errors.New("ledger: invalid mapping name")
	ErrMappingExists         = errors.New("ledger: mapping already active")
	ErrMappingPageLimit      = errors.New("ledger: mapping page limit exceeded")
	ErrInvalidHandle         = errors.New("ledger: invalid mapping handle")
	ErrStaleGeneration       = errors.New("ledger: stale mapping generation")
	ErrInvalidPage           = errors.New("ledger: page out of range")
	ErrInvalidPayload        = errors.New("ledger: invalid payload")
	ErrPrivateBudgetExceeded = errors.New("ledger: private page budget exceeded")
	ErrInvalidBudget         = errors.New("ledger: invalid private budget")
	ErrInvalidSnapshot       = errors.New("ledger: invalid snapshot")
)

// NewMmapCowPageLedger validates cfg and creates an empty ledger.
func NewMmapCowPageLedger(cfg LedgerConfig) (*MmapCowPageLedger, error) {
	if cfg.MaxPages < minConfigMaxPages || cfg.MaxPages > maxConfigMaxPages ||
		cfg.MaxPrivatePages < 0 ||
		cfg.PageSize < minConfigPageSize || cfg.PageSize > maxConfigPageSize {
		return nil, ErrInvalidConfig
	}
	return &MmapCowPageLedger{
		cfg:      cfg,
		budget:   cfg.MaxPrivatePages,
		mappings: make(map[string]*mappingRecord),
	}, nil
}

// resolveHandleLocked validates h against the live registry and returns its
// record. The caller must hold l.mu.
func (l *MmapCowPageLedger) resolveHandleLocked(h *MappingHandle) (*mappingRecord, error) {
	if h == nil || h.owner == nil || h.owner != l {
		return nil, ErrInvalidHandle
	}
	rec := l.mappings[h.name]
	if rec == nil || rec.closed || rec.generation != h.generation || rec.pageCount != h.pageCount {
		return nil, ErrStaleGeneration
	}
	return rec, nil
}

// Map registers a mapping of pageCount pages under name.
func (l *MmapCowPageLedger) Map(name string, pageCount int) (*MappingHandle, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if name == "" {
		return nil, ErrInvalidMapping
	}
	if pageCount < 1 || pageCount > l.cfg.MaxPages {
		return nil, ErrMappingPageLimit
	}
	previous := l.mappings[name]
	if previous != nil && !previous.closed {
		return nil, ErrMappingExists
	}

	generation := uint64(1)
	if previous != nil {
		generation = previous.generation + 1
	}
	rec := &mappingRecord{
		name:       name,
		generation: generation,
		pageCount:  pageCount,
		states:     make([]PageState, pageCount),
		contents:   make([][]byte, pageCount),
	}
	l.mappings[name] = rec
	l.stats.Maps++

	return &MappingHandle{
		name:       name,
		generation: generation,
		pageCount:  pageCount,
		owner:      l,
	}, nil
}

// Write stores data into page, allocating a private copy on first write.
func (l *MmapCowPageLedger) Write(h *MappingHandle, page int, data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	rec, err := l.resolveHandleLocked(h)
	if err != nil {
		return err
	}
	if page < 0 || page >= rec.pageCount {
		return ErrInvalidPage
	}
	if len(data) == 0 || len(data) > l.cfg.PageSize {
		return ErrInvalidPayload
	}

	if rec.states[page] == PageShared {
		if l.privatePages >= l.budget {
			return ErrPrivateBudgetExceeded
		}
		private := make([]byte, l.cfg.PageSize)
		copy(private, data)
		rec.contents[page] = private
		rec.states[page] = PagePrivateDirty
		l.privatePages++
		l.stats.CowAllocs++
		l.stats.PrivateAllocated++
	} else {
		private := rec.contents[page]
		clear(private)
		copy(private, data)
		rec.states[page] = PagePrivateDirty
	}

	l.stats.Writes++
	return nil
}

// Read returns the visible content and state of page.
func (l *MmapCowPageLedger) Read(h *MappingHandle, page int) ([]byte, PageState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	rec, err := l.resolveHandleLocked(h)
	if err != nil {
		return nil, PageShared, err
	}
	if page < 0 || page >= rec.pageCount {
		return nil, PageShared, ErrInvalidPage
	}

	l.stats.Reads++
	content := make([]byte, l.cfg.PageSize)
	if private := rec.contents[page]; private != nil {
		copy(content, private)
	}
	return content, rec.states[page], nil
}

// Msync clears the dirty bit of every listed page and returns how many changed.
func (l *MmapCowPageLedger) Msync(h *MappingHandle, pages []int) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	rec, err := l.resolveHandleLocked(h)
	if err != nil {
		return 0, err
	}
	if len(pages) == 0 {
		return 0, ErrInvalidPage
	}
	for _, page := range pages {
		if page < 0 || page >= rec.pageCount {
			return 0, ErrInvalidPage
		}
	}

	cleared := 0
	for _, page := range pages {
		if rec.states[page] == PagePrivateDirty {
			rec.states[page] = PagePrivateClean
			cleared++
		}
	}

	l.stats.Syncs++
	l.stats.SyncedPages += cleared
	return cleared, nil
}

// Munmap releases an active mapping and invalidates its generation.
func (l *MmapCowPageLedger) Munmap(h *MappingHandle) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	rec, err := l.resolveHandleLocked(h)
	if err != nil {
		return err
	}

	released := 0
	for page := range rec.states {
		if rec.states[page] != PageShared {
			released++
		}
	}
	l.privatePages -= released
	l.stats.PrivateReleased += released
	l.stats.Munmaps++
	rec.closed = true
	return nil
}

// PageState reports the page state of page.
func (l *MmapCowPageLedger) PageState(h *MappingHandle, page int) (PageState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	rec, err := l.resolveHandleLocked(h)
	if err != nil {
		return PageShared, err
	}
	if page < 0 || page >= rec.pageCount {
		return PageShared, ErrInvalidPage
	}
	return rec.states[page], nil
}

// DirtyPages lists the private dirty pages of a mapping in ascending order.
func (l *MmapCowPageLedger) DirtyPages(h *MappingHandle) ([]int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	rec, err := l.resolveHandleLocked(h)
	if err != nil {
		return nil, err
	}
	dirty := make([]int, 0)
	for page, state := range rec.states {
		if state == PagePrivateDirty {
			dirty = append(dirty, page)
		}
	}
	sort.Ints(dirty)
	return dirty, nil
}

// Snapshot exports the full ledger state with isolated slice copies.
func (l *MmapCowPageLedger) Snapshot() (LedgerSnapshot, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	names := make([]string, 0, len(l.mappings))
	for name := range l.mappings {
		names = append(names, name)
	}
	sort.Strings(names)

	mappings := make([]MappingSnapshot, 0, len(names))
	for _, name := range names {
		rec := l.mappings[name]
		states := append(make([]PageState, 0, len(rec.states)), rec.states...)
		contents := make([][]byte, len(rec.contents))
		for page, content := range rec.contents {
			if content != nil {
				contents[page] = append(make([]byte, 0, len(content)), content...)
			}
		}
		mappings = append(mappings, MappingSnapshot{
			Name:       rec.name,
			Generation: rec.generation,
			PageCount:  rec.pageCount,
			Closed:     rec.closed,
			States:     states,
			Contents:   contents,
		})
	}

	return LedgerSnapshot{
		MaxPages:      l.cfg.MaxPages,
		PageSize:      l.cfg.PageSize,
		PrivatePages:  l.privatePages,
		PrivateBudget: l.budget,
		Stats:         l.stats,
		Mappings:      mappings,
	}, nil
}

// Restore replaces the ledger state with snap.
func (l *MmapCowPageLedger) Restore(snap LedgerSnapshot) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if snap.MaxPages != l.cfg.MaxPages || snap.PageSize != l.cfg.PageSize {
		return ErrInvalidSnapshot
	}
	if snap.PrivatePages < 0 || snap.PrivateBudget < 0 {
		return ErrInvalidSnapshot
	}

	restored := make(map[string]*mappingRecord, len(snap.Mappings))
	for _, ms := range snap.Mappings {
		if ms.Name == "" || ms.PageCount < 1 || ms.PageCount > snap.MaxPages ||
			len(ms.States) != ms.PageCount || len(ms.Contents) != ms.PageCount {
			return ErrInvalidSnapshot
		}
		for _, state := range ms.States {
			if state < PageShared || state > PagePrivateDirty {
				return ErrInvalidSnapshot
			}
		}
		states := append(make([]PageState, 0, ms.PageCount), ms.States...)
		contents := make([][]byte, ms.PageCount)
		for page, content := range ms.Contents {
			if content == nil {
				continue
			}
			if len(content) != snap.PageSize {
				return ErrInvalidSnapshot
			}
			contents[page] = append(make([]byte, 0, len(content)), content...)
		}
		if _, exists := restored[ms.Name]; exists {
			return ErrInvalidSnapshot
		}
		restored[ms.Name] = &mappingRecord{
			name:       ms.Name,
			generation: ms.Generation,
			pageCount:  ms.PageCount,
			closed:     ms.Closed,
			states:     states,
			contents:   contents,
		}
	}

	l.mappings = restored
	l.privatePages = snap.PrivatePages
	l.budget = snap.PrivateBudget
	l.stats = snap.Stats
	return nil
}

// Stats returns the ledger counters.
func (l *MmapCowPageLedger) Stats() (LedgerStats, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats, nil
}

// Generation returns the latest issued generation for name.
func (l *MmapCowPageLedger) Generation(name string) (uint64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if rec := l.mappings[name]; rec != nil {
		return rec.generation, nil
	}
	return 0, nil
}

// PrivatePageCount returns the number of live private pages.
func (l *MmapCowPageLedger) PrivatePageCount() (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.privatePages, nil
}

// MappingNames lists active mapping names in ascending order.
func (l *MmapCowPageLedger) MappingNames() ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	names := make([]string, 0, len(l.mappings))
	for name, rec := range l.mappings {
		if !rec.closed {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, nil
}

// SetPrivateBudget replaces the private page budget.
func (l *MmapCowPageLedger) SetPrivateBudget(limit int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if limit < 0 || limit < l.privatePages {
		return ErrInvalidBudget
	}
	l.budget = limit
	return nil
}

// Name returns the mapping name recorded in the handle.
func (h *MappingHandle) Name() (string, error) {
	if h == nil {
		return "", ErrInvalidHandle
	}
	return h.name, nil
}

// Generation returns the generation recorded in the handle.
func (h *MappingHandle) Generation() (uint64, error) {
	if h == nil {
		return 0, ErrInvalidHandle
	}
	return h.generation, nil
}

// PageCount returns the page count recorded in the handle.
func (h *MappingHandle) PageCount() (int, error) {
	if h == nil {
		return 0, ErrInvalidHandle
	}
	return h.pageCount, nil
}
