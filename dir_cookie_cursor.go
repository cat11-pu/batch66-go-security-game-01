package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors reported while walking directory streams and validating position
// cookies.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrDirExists        = errors.New("directory already exists")
	ErrDirNotFound      = errors.New("directory not found")
	ErrEntryExists      = errors.New("entry already exists")
	ErrEntryNotFound    = errors.New("entry not found")
	ErrStreamNotFound   = errors.New("stream not found")
	ErrStreamClosed     = errors.New("stream closed")
	ErrCookieStale      = errors.New("position cookie stale")
	ErrCookieBackward   = errors.New("position cookie moved backward")
	ErrCookieForeign    = errors.New("position cookie belongs to another stream")
	ErrBatchBudget      = errors.New("read batch budget exhausted")
	ErrGenerationBudget = errors.New("cookie generation budget exhausted")
	ErrBadSnapshot      = errors.New("malformed cursor snapshot")
)

// DirCursorConfig bounds one read and the number of directory generations.
// A non-positive bound means no limit.
type DirCursorConfig struct {
	MaxBatch            int
	MaxCookieGeneration int
}

// StreamID identifies one open directory stream.
type StreamID uint64

// Cookie is the position handed back by ReadDir and required by the next read.
type Cookie struct {
	DirID      string
	Generation int
	Offset     int
	Stream     StreamID
}

// DirBatch is the result of one ReadDir call. Next is the cookie the caller
// must present for the following read.
type DirBatch struct {
	Entries []string
	Next    Cookie
	EOF     bool
}

// DirCursorStats reports directory stream occupancy.
type DirCursorStats struct {
	Directories   int
	Entries       int
	Streams       int
	OpenStreams   int
	Reads         int
	StaleReads    int
	ClosedStreams int
}

const (
	snapshotMagic   = "gsb/batch66-go-safety-sys-07/dir-cookie-cursor"
	snapshotVersion = 1
)

type dirState struct {
	id         string
	entries    []string
	known      map[string]struct{}
	generation int
}

type streamState struct {
	id    StreamID
	dirID string
	open  bool
	pos   Cookie
}

type snapshotPayload struct {
	Magic        string           `json:"magic"`
	Version      int              `json:"version"`
	NextStreamID StreamID         `json:"next_stream_id"`
	Dirs         []snapshotDir    `json:"dirs"`
	Streams      []snapshotStream `json:"streams"`
}

type snapshotDir struct {
	ID         string   `json:"id"`
	Generation int      `json:"generation"`
	Entries    []string `json:"entries"`
}

type snapshotStream struct {
	ID    StreamID `json:"id"`
	DirID string   `json:"dir_id"`
	Open  bool     `json:"open"`
	Pos   Cookie   `json:"pos"`
}

// DirCookieCursor owns directories, open streams and the position cookies
// handed out by each stream.
type DirCookieCursor struct {
	cfg DirCursorConfig

	mu sync.Mutex

	dirs       map[string]*dirState
	streams    map[StreamID]*streamState
	nextStream StreamID

	reads      int
	staleReads int
}

// NewDirCookieCursor builds an empty cursor store with the given bounds.
func NewDirCookieCursor(cfg DirCursorConfig) *DirCookieCursor {
	return &DirCookieCursor{
		cfg:     cfg,
		dirs:    make(map[string]*dirState),
		streams: make(map[StreamID]*streamState),
	}
}

// Config returns the bounds the store was built with.
func (c *DirCookieCursor) Config() DirCursorConfig {
	return c.cfg
}

func cookieAt(stream *streamState, generation, offset int) Cookie {
	return Cookie{
		DirID:      stream.dirID,
		Generation: generation,
		Offset:     offset,
		Stream:     stream.id,
	}
}

func (c *DirCookieCursor) generationCapped(directory *dirState) bool {
	return c.cfg.MaxCookieGeneration > 0 && directory.generation >= c.cfg.MaxCookieGeneration
}

// CreateDir registers a directory with its initial entry names.
func (c *DirCookieCursor) CreateDir(dirID string, entries []string) error {
	if dirID == "" || len(entries) == 0 {
		return ErrInvalidRequest
	}

	names := make([]string, 0, len(entries))
	known := make(map[string]struct{}, len(entries))
	for _, name := range entries {
		if name == "" {
			return ErrInvalidRequest
		}
		if _, duplicate := known[name]; duplicate {
			return ErrInvalidRequest
		}
		known[name] = struct{}{}
		names = append(names, name)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.dirs[dirID]; exists {
		return ErrDirExists
	}
	c.dirs[dirID] = &dirState{
		id:         dirID,
		entries:    names,
		known:      known,
		generation: 1,
	}
	return nil
}

// AddEntry appends one entry and returns the directory generation after the
// change.
func (c *DirCookieCursor) AddEntry(dirID, name string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	directory, ok := c.dirs[dirID]
	if !ok {
		return 0, ErrDirNotFound
	}
	if name == "" {
		return 0, ErrInvalidRequest
	}
	if c.generationCapped(directory) {
		return 0, ErrGenerationBudget
	}
	if _, exists := directory.known[name]; exists {
		return 0, ErrEntryExists
	}

	directory.entries = append(directory.entries, name)
	directory.known[name] = struct{}{}
	directory.generation++
	return directory.generation, nil
}

// RemoveEntry removes one entry and returns the directory generation after the
// change.
func (c *DirCookieCursor) RemoveEntry(dirID, name string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	directory, ok := c.dirs[dirID]
	if !ok {
		return 0, ErrDirNotFound
	}
	if name == "" {
		return 0, ErrInvalidRequest
	}
	if c.generationCapped(directory) {
		return 0, ErrGenerationBudget
	}

	index := -1
	for i, candidate := range directory.entries {
		if candidate == name {
			index = i
			break
		}
	}
	if index < 0 {
		return 0, ErrEntryNotFound
	}

	remaining := make([]string, 0, len(directory.entries)-1)
	remaining = append(remaining, directory.entries[:index]...)
	remaining = append(remaining, directory.entries[index+1:]...)
	directory.entries = remaining
	delete(directory.known, name)
	directory.generation++
	return directory.generation, nil
}

// Open starts a new stream positioned at the beginning of the current
// generation.
func (c *DirCookieCursor) Open(dirID string) (StreamID, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	directory, ok := c.dirs[dirID]
	if !ok {
		return 0, ErrDirNotFound
	}

	c.nextStream++
	id := c.nextStream
	stream := &streamState{
		id:    id,
		dirID: dirID,
		open:  true,
		pos:   Cookie{DirID: dirID, Generation: directory.generation, Offset: 0, Stream: id},
	}
	c.streams[id] = stream
	return id, nil
}

// Close ends a stream and invalidates every cookie it handed out.
func (c *DirCookieCursor) Close(stream StreamID) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	target, ok := c.streams[stream]
	if !ok {
		return ErrStreamNotFound
	}
	if !target.open {
		return ErrStreamClosed
	}
	target.open = false
	return nil
}

// ReadDir returns up to max entries after the position described by prev. A
// zero cookie starts at the beginning of the current generation.
func (c *DirCookieCursor) ReadDir(stream StreamID, prev Cookie, max int) (DirBatch, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	current, ok := c.streams[stream]
	if !ok {
		return DirBatch{}, ErrStreamNotFound
	}
	if !current.open {
		return DirBatch{}, ErrStreamClosed
	}
	if max <= 0 {
		return DirBatch{}, ErrInvalidRequest
	}

	directory := c.dirs[current.dirID]

	start := 0
	generation := directory.generation

	if prev != (Cookie{}) {
		if prev.Stream != current.id {
			return DirBatch{}, ErrCookieForeign
		}
		if prev.DirID != current.dirID {
			return DirBatch{}, ErrInvalidRequest
		}
		if prev.Generation != directory.generation {
			c.staleReads++
			current.pos = cookieAt(current, directory.generation, 0)
			return DirBatch{}, ErrCookieStale
		}
		if prev.Offset < 0 || prev.Offset > len(directory.entries) {
			return DirBatch{}, ErrInvalidRequest
		}
		if current.pos.Generation == directory.generation && prev.Offset < current.pos.Offset {
			return DirBatch{}, ErrCookieBackward
		}
		start = prev.Offset
	}

	available := len(directory.entries) - start
	take := max
	if take > available {
		take = available
	}
	if c.cfg.MaxBatch > 0 && take > c.cfg.MaxBatch {
		return DirBatch{}, ErrBatchBudget
	}

	end := start + take
	entries := make([]string, 0, take)
	entries = append(entries, directory.entries[start:end]...)

	eof := end >= len(directory.entries)
	next := cookieAt(current, generation, end)
	if eof {
		current.pos = cookieAt(current, generation, start)
	} else {
		current.pos = next
	}
	c.reads++

	return DirBatch{Entries: entries, Next: next, EOF: eof}, nil
}

// Seek moves a stream forward to target inside the current generation.
func (c *DirCookieCursor) Seek(stream StreamID, target Cookie) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	current, ok := c.streams[stream]
	if !ok {
		return ErrStreamNotFound
	}
	if !current.open {
		return ErrStreamClosed
	}

	directory := c.dirs[current.dirID]
	if target.DirID != current.dirID {
		return ErrInvalidRequest
	}
	if target.Generation != directory.generation {
		return ErrCookieStale
	}
	if target.Offset < 0 || target.Offset > len(directory.entries) {
		return ErrInvalidRequest
	}
	if current.pos.Generation == directory.generation && target.Offset < current.pos.Offset {
		return ErrCookieBackward
	}

	current.pos = cookieAt(current, directory.generation, target.Offset)
	return nil
}

// Position returns the current position cookie of a stream.
func (c *DirCookieCursor) Position(stream StreamID) (Cookie, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	current, ok := c.streams[stream]
	if !ok {
		return Cookie{}, ErrStreamNotFound
	}
	if !current.open {
		return Cookie{}, ErrStreamClosed
	}
	return current.pos, nil
}

// Generation returns the current generation of one directory.
func (c *DirCookieCursor) Generation(dirID string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	directory, ok := c.dirs[dirID]
	if !ok {
		return 0, ErrDirNotFound
	}
	return directory.generation, nil
}

// Stats reports directories, entries, streams and read counters.
func (c *DirCookieCursor) Stats() DirCursorStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := DirCursorStats{
		Directories: len(c.dirs),
		Reads:       c.reads,
		StaleReads:  c.staleReads,
	}
	for _, directory := range c.dirs {
		stats.Entries += len(directory.entries)
	}
	stats.Streams = len(c.streams)
	for _, stream := range c.streams {
		if stream.open {
			stats.OpenStreams++
		} else {
			stats.ClosedStreams++
		}
	}
	return stats
}

// Snapshot exports directories, generations, streams and their positions.
func (c *DirCookieCursor) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	dirIDs := make([]string, 0, len(c.dirs))
	for dirID := range c.dirs {
		dirIDs = append(dirIDs, dirID)
	}
	sort.Strings(dirIDs)

	payload := snapshotPayload{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		NextStreamID: c.nextStream,
		Dirs:         make([]snapshotDir, 0, len(dirIDs)),
		Streams:      make([]snapshotStream, 0, len(c.streams)),
	}
	for _, dirID := range dirIDs {
		directory := c.dirs[dirID]
		entries := append([]string(nil), directory.entries...)
		payload.Dirs = append(payload.Dirs, snapshotDir{
			ID:         directory.id,
			Generation: directory.generation,
			Entries:    entries,
		})
	}

	streamIDs := make([]StreamID, 0, len(c.streams))
	for id := range c.streams {
		streamIDs = append(streamIDs, id)
	}
	sort.Slice(streamIDs, func(i, j int) bool {
		return streamIDs[i] < streamIDs[j]
	})
	for _, id := range streamIDs {
		stream := c.streams[id]
		payload.Streams = append(payload.Streams, snapshotStream{
			ID:    stream.id,
			DirID: stream.dirID,
			Open:  stream.open,
			Pos:   stream.pos,
		})
	}

	return json.Marshal(payload)
}

// Restore replaces the whole cursor state from a snapshot.
func (c *DirCookieCursor) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var payload snapshotPayload
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}

	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	dirs := make(map[string]*dirState, len(payload.Dirs))
	for _, snapshotDir := range payload.Dirs {
		if snapshotDir.ID == "" || snapshotDir.Generation < 1 {
			return ErrBadSnapshot
		}
		if _, duplicate := dirs[snapshotDir.ID]; duplicate {
			return ErrBadSnapshot
		}
		known := make(map[string]struct{}, len(snapshotDir.Entries))
		entries := make([]string, 0, len(snapshotDir.Entries))
		for _, name := range snapshotDir.Entries {
			if name == "" {
				return ErrBadSnapshot
			}
			if _, duplicate := known[name]; duplicate {
				return ErrBadSnapshot
			}
			known[name] = struct{}{}
			entries = append(entries, name)
		}
		dirs[snapshotDir.ID] = &dirState{
			id:         snapshotDir.ID,
			entries:    entries,
			known:      known,
			generation: snapshotDir.Generation,
		}
	}

	streams := make(map[StreamID]*streamState, len(payload.Streams))
	var maxStreamID StreamID
	for _, snapshotStream := range payload.Streams {
		if snapshotStream.ID == 0 {
			return ErrBadSnapshot
		}
		if _, exists := dirs[snapshotStream.DirID]; !exists {
			return ErrBadSnapshot
		}
		if snapshotStream.Pos.Stream != snapshotStream.ID ||
			snapshotStream.Pos.DirID != snapshotStream.DirID ||
			snapshotStream.Pos.Offset < 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := streams[snapshotStream.ID]; duplicate {
			return ErrBadSnapshot
		}
		streams[snapshotStream.ID] = &streamState{
			id:    snapshotStream.ID,
			dirID: snapshotStream.DirID,
			open:  snapshotStream.Open,
			pos:   snapshotStream.Pos,
		}
		if snapshotStream.ID > maxStreamID {
			maxStreamID = snapshotStream.ID
		}
	}

	nextStreamID := payload.NextStreamID
	if nextStreamID < maxStreamID {
		nextStreamID = maxStreamID
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.dirs = dirs
	c.streams = streams
	c.nextStream = nextStreamID
	c.reads = 0
	c.staleReads = 0
	return nil
}
