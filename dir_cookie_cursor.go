package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// DirCookieCursor owns directories, open streams and the position cookies
// handed out by each stream.
type DirCookieCursor struct {
	cfg DirCursorConfig

	mu sync.Mutex
}

// NewDirCookieCursor builds an empty cursor store with the given bounds.
func NewDirCookieCursor(cfg DirCursorConfig) *DirCookieCursor {
	return &DirCookieCursor{cfg: cfg}
}

// Config returns the bounds the store was built with.
func (c *DirCookieCursor) Config() DirCursorConfig {
	return c.cfg
}

// CreateDir registers a directory with its initial entry names.
func (c *DirCookieCursor) CreateDir(dirID string, entries []string) error {
	return errNotImplemented
}

// AddEntry appends one entry and returns the directory generation after the
// change.
func (c *DirCookieCursor) AddEntry(dirID, name string) (int, error) {
	return 0, errNotImplemented
}

// RemoveEntry removes one entry and returns the directory generation after the
// change.
func (c *DirCookieCursor) RemoveEntry(dirID, name string) (int, error) {
	return 0, errNotImplemented
}

// Open starts a new stream positioned at the beginning of the current
// generation.
func (c *DirCookieCursor) Open(dirID string) (StreamID, error) {
	return 0, errNotImplemented
}

// Close ends a stream and invalidates every cookie it handed out.
func (c *DirCookieCursor) Close(stream StreamID) error {
	return errNotImplemented
}

// ReadDir returns up to max entries after the position described by prev. A
// zero cookie starts at the beginning of the current generation.
func (c *DirCookieCursor) ReadDir(stream StreamID, prev Cookie, max int) (DirBatch, error) {
	return DirBatch{}, errNotImplemented
}

// Seek moves a stream forward to target inside the current generation.
func (c *DirCookieCursor) Seek(stream StreamID, target Cookie) error {
	return errNotImplemented
}

// Position returns the current position cookie of a stream.
func (c *DirCookieCursor) Position(stream StreamID) (Cookie, error) {
	return Cookie{}, errNotImplemented
}

// Generation returns the current generation of one directory.
func (c *DirCookieCursor) Generation(dirID string) (int, error) {
	return 0, errNotImplemented
}

// Stats reports directories, entries, streams and read counters.
func (c *DirCookieCursor) Stats() DirCursorStats {
	return DirCursorStats{}
}

// Snapshot exports directories, generations, streams and their positions.
func (c *DirCookieCursor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole cursor state from a snapshot.
func (c *DirCookieCursor) Restore(data []byte) error {
	return errNotImplemented
}
