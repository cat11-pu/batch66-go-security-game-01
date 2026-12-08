package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while registering chunks, admitting loads, granting leases,
// unloading chunks and restoring snapshots.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInvalidFrame     = errors.New("invalid frame")
	ErrFrameRegression  = errors.New("frame cannot move backwards")
	ErrChunkExists      = errors.New("chunk already registered")
	ErrChunkNotFound    = errors.New("chunk not found")
	ErrDuplicateRequest = errors.New("load request already registered")
	ErrRequestPending   = errors.New("chunk already has a pending load request")
	ErrChunkResident    = errors.New("chunk is already resident")
	ErrChunkNotResident = errors.New("chunk is not resident")
	ErrUnloadPending    = errors.New("chunk is waiting for unload")
	ErrInvalidHolder    = errors.New("invalid lease holder")
	ErrLeaseExpired     = errors.New("lease generation expired")
	ErrBadSnapshot      = errors.New("malformed scene snapshot")
)

// ChunkState is the residency state of one scene chunk.
type ChunkState string

// Chunk residency states.
const (
	ChunkNotResident        ChunkState = "not_resident"
	ChunkResidentState      ChunkState = "resident"
	ChunkUnloadPendingState ChunkState = "unload_pending"
)

// SceneConfig carries the per-frame byte budget and the per-frame chunk bound.
type SceneConfig struct {
	FrameByteBudget  int
	FrameChunkBudget int
}

// ChunkInfo is the visible state of one scene chunk.
type ChunkInfo struct {
	ChunkID    string
	SizeBytes  int
	State      ChunkState
	Generation int
	Leases     int
}

// LeaseTicket is one reference lease bound to a residency generation.
type LeaseTicket struct {
	TicketID   int64
	ChunkID    string
	Holder     string
	Generation int
}

// LoadAdmission is one load request decided in a frame.
type LoadAdmission struct {
	ChunkID    string
	RequestSeq int64
	Priority   int
	SizeBytes  int
	Generation int
}

// FrameLoadResult reports the requests admitted and skipped in one frame.
type FrameLoadResult struct {
	Frame     int
	BytesUsed int
	Admitted  []LoadAdmission
	Skipped   []LoadAdmission
}

// UnloadTicket reports one unload request and whether it completed at once.
type UnloadTicket struct {
	ChunkID    string
	Generation int
	Completed  bool
}

// SceneStats reports the current residency table occupancy.
type SceneStats struct {
	Chunks        int
	Resident      int
	UnloadPending int
	ActiveLeases  int
	PendingLoads  int
	AdmittedTotal int
}

const (
	snapshotMagic   = "gsb/batch66-go-game-dev-08/scene-chunk-lease"
	snapshotVersion = 1
)

// validHolders is the closed set of subsystems allowed to hold a chunk lease.
var validHolders = map[string]struct{}{
	"physics": {},
	"render":  {},
	"ai":      {},
	"audio":   {},
}

type chunkRecord struct {
	id         string
	sizeBytes  int
	state      ChunkState
	generation int
}

type loadRequest struct {
	chunkID  string
	priority int
	seq      int64
}

type snapshotChunk struct {
	ID         string     `json:"id"`
	SizeBytes  int        `json:"size_bytes"`
	State      ChunkState `json:"state"`
	Generation int        `json:"generation"`
}

type snapshotTicket struct {
	TicketID   int64  `json:"ticket_id"`
	ChunkID    string `json:"chunk_id"`
	Holder     string `json:"holder"`
	Generation int    `json:"generation"`
}

type snapshotRequest struct {
	ChunkID  string `json:"chunk_id"`
	Priority int    `json:"priority"`
	Seq      int64  `json:"seq"`
}

type snapshotDocument struct {
	Magic         string            `json:"magic"`
	Version       int               `json:"version"`
	Frame         int               `json:"frame"`
	NextTicketID  int64             `json:"next_ticket_id"`
	AdmittedTotal int               `json:"admitted_total"`
	Config        SceneConfig       `json:"config"`
	Chunks        []snapshotChunk   `json:"chunks"`
	Tickets       []snapshotTicket  `json:"tickets"`
	Pending       []snapshotRequest `json:"pending"`
	UsedSeqs      []int64           `json:"used_seqs"`
}

// SceneChunkLease owns the chunk residency table, the per-generation lease
// tickets and the per-frame load admission. All state transitions happen
// under one mutex so a residency switch, its lease count and the completion
// of an unload are observable only as one atomic step.
type SceneChunkLease struct {
	mu sync.Mutex

	cfg SceneConfig

	frame int

	chunks map[string]*chunkRecord

	// tickets holds exactly the currently valid leases keyed by their
	// monotonic ticket id. Released tickets are deleted, so a chunk's lease
	// count is derived from live records and a stale generation release can
	// never decrement the current generation's count.
	tickets map[int64]*LeaseTicket

	nextTicketID int64

	// pending is the queue of requests not yet admitted, kept in registration
	// order. LoadFrame scans a deterministic priority/sequence view of it.
	pending []*loadRequest

	// usedSeqs is the global dedup set of every request sequence accepted.
	usedSeqs map[int64]struct{}

	admittedTotal int
}

// NewSceneChunkLease builds an empty residency table with the given budgets.
func NewSceneChunkLease(cfg SceneConfig) *SceneChunkLease {
	return &SceneChunkLease{
		cfg:      cfg,
		chunks:   make(map[string]*chunkRecord),
		tickets:  make(map[int64]*LeaseTicket),
		usedSeqs: make(map[int64]struct{}),
	}
}

// Config returns the budgets the table was built with.
func (s *SceneChunkLease) Config() SceneConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetFrame moves the deterministic frame counter. The frame cannot move
// backwards.
func (s *SceneChunkLease) SetFrame(frame int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if frame < 0 {
		return ErrInvalidFrame
	}
	if frame < s.frame {
		return ErrFrameRegression
	}
	s.frame = frame
	return nil
}

// Frame returns the current frame counter.
func (s *SceneChunkLease) Frame() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.frame
}

// RegisterChunk adds one scene chunk with its byte size to the residency
// table.
func (s *SceneChunkLease) RegisterChunk(chunkID string, sizeBytes int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if chunkID == "" || sizeBytes <= 0 {
		return ErrInvalidRequest
	}
	if _, exists := s.chunks[chunkID]; exists {
		return ErrChunkExists
	}
	s.chunks[chunkID] = &chunkRecord{
		id:         chunkID,
		sizeBytes:  sizeBytes,
		state:      ChunkNotResident,
		generation: 0,
	}
	return nil
}

// RequestLoad queues one load request bound to a request sequence.
func (s *SceneChunkLease) RequestLoad(chunkID string, priority int, requestSeq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if chunkID == "" || priority < 0 || requestSeq <= 0 {
		return ErrInvalidRequest
	}
	chunk, ok := s.chunks[chunkID]
	if !ok {
		return ErrChunkNotFound
	}
	if _, used := s.usedSeqs[requestSeq]; used {
		return ErrDuplicateRequest
	}
	switch chunk.state {
	case ChunkResidentState:
		return ErrChunkResident
	case ChunkUnloadPendingState:
		return ErrUnloadPending
	case ChunkNotResident:
		// The chunk is waiting for its first or next residency generation.
	}
	for _, request := range s.pending {
		if request.chunkID == chunkID {
			return ErrRequestPending
		}
	}
	s.usedSeqs[requestSeq] = struct{}{}
	s.pending = append(s.pending, &loadRequest{
		chunkID:  chunkID,
		priority: priority,
		seq:      requestSeq,
	})
	return nil
}

// LoadFrame admits as many pending load requests as the frame budgets allow.
func (s *SceneChunkLease) LoadFrame() (FrameLoadResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := FrameLoadResult{Frame: s.frame}
	if len(s.pending) == 0 {
		return result, nil
	}

	ordered := make([]*loadRequest, len(s.pending))
	copy(ordered, s.pending)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].priority != ordered[j].priority {
			return ordered[i].priority > ordered[j].priority
		}
		return ordered[i].seq < ordered[j].seq
	})

	remainingBytes := s.cfg.FrameByteBudget
	remainingChunks := s.cfg.FrameChunkBudget
	admittedSeqs := make(map[int64]struct{})

	for _, request := range ordered {
		chunk := s.chunks[request.chunkID]
		if chunk == nil || chunk.state != ChunkNotResident {
			// A request whose chunk already moved on is stale; drop it from
			// the queue rather than admitting it twice.
			admittedSeqs[request.seq] = struct{}{}
			continue
		}

		generation := targetGeneration(chunk)
		admission := LoadAdmission{
			ChunkID:    request.chunkID,
			RequestSeq: request.seq,
			Priority:   request.priority,
			SizeBytes:  chunk.sizeBytes,
			Generation: generation,
		}

		if remainingChunks > 0 && chunk.sizeBytes <= remainingBytes {
			chunk.generation = generation
			chunk.state = ChunkResidentState
			remainingBytes -= chunk.sizeBytes
			remainingChunks--
			s.admittedTotal++
			result.BytesUsed += chunk.sizeBytes
			result.Admitted = append(result.Admitted, admission)
			admittedSeqs[request.seq] = struct{}{}
		} else {
			// The request does not fit this frame's hard budgets. It is
			// skipped without consuming budget and stays queued in its
			// deterministic order for the next frame.
			result.Skipped = append(result.Skipped, admission)
		}
	}

	if len(admittedSeqs) > 0 {
		kept := s.pending[:0]
		for _, request := range s.pending {
			if _, done := admittedSeqs[request.seq]; done {
				continue
			}
			kept = append(kept, request)
		}
		s.pending = kept
	}

	return result, nil
}

// AcquireLease grants one lease bound to the current residency generation.
func (s *SceneChunkLease) AcquireLease(chunkID, holder string) (LeaseTicket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	chunk, ok := s.chunks[chunkID]
	if !ok {
		return LeaseTicket{}, ErrChunkNotFound
	}
	if _, valid := validHolders[holder]; !valid {
		return LeaseTicket{}, ErrInvalidHolder
	}
	switch chunk.state {
	case ChunkResidentState:
		// The chunk is live at chunk.generation.
	case ChunkUnloadPendingState:
		return LeaseTicket{}, ErrUnloadPending
	case ChunkNotResident:
		return LeaseTicket{}, ErrChunkNotResident
	}

	s.nextTicketID++
	ticket := LeaseTicket{
		TicketID:   s.nextTicketID,
		ChunkID:    chunk.id,
		Holder:     holder,
		Generation: chunk.generation,
	}
	s.tickets[ticket.TicketID] = &ticket
	return ticket, nil
}

// ReleaseLease releases one lease ticket. A ticket is accepted only when it
// is still live, matches the issued record and its generation equals the
// chunk's current residency generation; every rejection leaves counts and
// state untouched.
func (s *SceneChunkLease) ReleaseLease(ticket LeaseTicket) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.tickets[ticket.TicketID]
	if !ok {
		// Unknown ticket id or already released (the record is deleted on
		// release). Either way it must not move any count.
		return ErrLeaseExpired
	}
	if record.ChunkID != ticket.ChunkID ||
		record.Holder != ticket.Holder ||
		record.Generation != ticket.Generation {
		return ErrLeaseExpired
	}

	chunk, ok := s.chunks[record.ChunkID]
	if !ok {
		delete(s.tickets, record.TicketID)
		return ErrLeaseExpired
	}
	if record.Generation != chunk.generation {
		return ErrLeaseExpired
	}
	if chunk.state != ChunkResidentState && chunk.state != ChunkUnloadPendingState {
		return ErrLeaseExpired
	}

	// Commit the release: remove the live ticket first, then potentially
	// finish a waiting unload in the same critical section.
	delete(s.tickets, record.TicketID)

	if chunk.state == ChunkUnloadPendingState && s.leaseCountLocked(chunk.id) == 0 {
		s.completeUnloadLocked(chunk)
	}
	return nil
}

// RequestUnload registers an unload request for a resident chunk. If leases
// are still outstanding the chunk enters the unload-pending state and the
// returned ticket is unfinished; otherwise the unload completes immediately
// and the residency generation advances.
func (s *SceneChunkLease) RequestUnload(chunkID string) (UnloadTicket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	chunk, ok := s.chunks[chunkID]
	if !ok {
		return UnloadTicket{}, ErrChunkNotFound
	}
	switch chunk.state {
	case ChunkNotResident:
		return UnloadTicket{}, ErrChunkNotResident
	case ChunkUnloadPendingState:
		return UnloadTicket{}, ErrUnloadPending
	case ChunkResidentState:
		generation := chunk.generation
		if s.leaseCountLocked(chunk.id) > 0 {
			chunk.state = ChunkUnloadPendingState
			return UnloadTicket{
				ChunkID:    chunkID,
				Generation: generation,
				Completed:  false,
			}, nil
		}
		s.completeUnloadLocked(chunk)
		return UnloadTicket{
			ChunkID:    chunkID,
			Generation: generation,
			Completed:  true,
		}, nil
	}
	return UnloadTicket{}, ErrChunkNotResident
}

// Chunk returns one chunk by identifier.
func (s *SceneChunkLease) Chunk(chunkID string) (ChunkInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	chunk, ok := s.chunks[chunkID]
	if !ok {
		return ChunkInfo{}, false
	}
	return ChunkInfo{
		ChunkID:    chunk.id,
		SizeBytes:  chunk.sizeBytes,
		State:      chunk.state,
		Generation: chunk.generation,
		Leases:     s.leaseCountLocked(chunk.id),
	}, true
}

// LeaseCount returns the active lease count of one chunk.
func (s *SceneChunkLease) LeaseCount(chunkID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leaseCountLocked(chunkID)
}

// Stats reports chunk, lease and pending request counts.
func (s *SceneChunkLease) Stats() SceneStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := SceneStats{
		Chunks:        len(s.chunks),
		ActiveLeases:  len(s.tickets),
		PendingLoads:  len(s.pending),
		AdmittedTotal: s.admittedTotal,
	}
	for _, chunk := range s.chunks {
		switch chunk.state {
		case ChunkResidentState:
			stats.Resident++
		case ChunkUnloadPendingState:
			stats.UnloadPending++
		}
	}
	return stats
}

// Snapshot exports frame, chunk states and generations, active tickets,
// pending requests and used request sequences.
func (s *SceneChunkLease) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	document := snapshotDocument{
		Magic:         snapshotMagic,
		Version:       snapshotVersion,
		Frame:         s.frame,
		NextTicketID:  s.nextTicketID,
		AdmittedTotal: s.admittedTotal,
		Config:        s.cfg,
		Chunks:        make([]snapshotChunk, 0, len(s.chunks)),
		Tickets:       make([]snapshotTicket, 0, len(s.tickets)),
		Pending:       make([]snapshotRequest, 0, len(s.pending)),
		UsedSeqs:      make([]int64, 0, len(s.usedSeqs)),
	}

	chunkIDs := make([]string, 0, len(s.chunks))
	for id := range s.chunks {
		chunkIDs = append(chunkIDs, id)
	}
	sort.Strings(chunkIDs)
	for _, id := range chunkIDs {
		chunk := s.chunks[id]
		document.Chunks = append(document.Chunks, snapshotChunk{
			ID:         chunk.id,
			SizeBytes:  chunk.sizeBytes,
			State:      chunk.state,
			Generation: chunk.generation,
		})
	}

	ticketIDs := make([]int64, 0, len(s.tickets))
	for id := range s.tickets {
		ticketIDs = append(ticketIDs, id)
	}
	sort.Slice(ticketIDs, func(i, j int) bool { return ticketIDs[i] < ticketIDs[j] })
	for _, id := range ticketIDs {
		ticket := s.tickets[id]
		document.Tickets = append(document.Tickets, snapshotTicket{
			TicketID:   ticket.TicketID,
			ChunkID:    ticket.ChunkID,
			Holder:     ticket.Holder,
			Generation: ticket.Generation,
		})
	}

	for _, request := range s.pending {
		document.Pending = append(document.Pending, snapshotRequest{
			ChunkID:  request.chunkID,
			Priority: request.priority,
			Seq:      request.seq,
		})
	}

	usedSeqs := make([]int64, 0, len(s.usedSeqs))
	for seq := range s.usedSeqs {
		usedSeqs = append(usedSeqs, seq)
	}
	sort.Slice(usedSeqs, func(i, j int) bool { return usedSeqs[i] < usedSeqs[j] })
	document.UsedSeqs = usedSeqs

	data, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole residency table state from a snapshot. A nil or
// unrecognizable payload is rejected with ErrBadSnapshot and the live state
// is left untouched.
func (s *SceneChunkLease) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return ErrBadSnapshot
	}
	if document.Magic != snapshotMagic || document.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&document); err != nil {
		return err
	}

	chunks := make(map[string]*chunkRecord, len(document.Chunks))
	for _, item := range document.Chunks {
		chunks[item.ID] = &chunkRecord{
			id:         item.ID,
			sizeBytes:  item.SizeBytes,
			state:      item.State,
			generation: item.Generation,
		}
	}

	tickets := make(map[int64]*LeaseTicket, len(document.Tickets))
	for _, item := range document.Tickets {
		ticket := LeaseTicket{
			TicketID:   item.TicketID,
			ChunkID:    item.ChunkID,
			Holder:     item.Holder,
			Generation: item.Generation,
		}
		tickets[ticket.TicketID] = &ticket
	}

	pending := make([]*loadRequest, 0, len(document.Pending))
	for _, item := range document.Pending {
		pending = append(pending, &loadRequest{
			chunkID:  item.ChunkID,
			priority: item.Priority,
			seq:      item.Seq,
		})
	}

	usedSeqs := make(map[int64]struct{}, len(document.UsedSeqs))
	for _, seq := range document.UsedSeqs {
		usedSeqs[seq] = struct{}{}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = document.Config
	s.frame = document.Frame
	s.chunks = chunks
	s.tickets = tickets
	s.pending = pending
	s.usedSeqs = usedSeqs
	s.nextTicketID = document.NextTicketID
	s.admittedTotal = document.AdmittedTotal
	return nil
}

// leaseCountLocked counts the live tickets bound to one chunk. The caller
// must hold s.mu.
func (s *SceneChunkLease) leaseCountLocked(chunkID string) int {
	count := 0
	for _, ticket := range s.tickets {
		if ticket.ChunkID == chunkID {
			count++
		}
	}
	return count
}

// completeUnloadLocked finishes an unload whose request is registered and
// whose lease set is empty. It retires the current residency generation and
// advances the chunk to the next one, and defensively drops any ticket still
// referencing the chunk so an unloaded chunk can never keep a valid lease.
// The caller must hold s.mu.
func (s *SceneChunkLease) completeUnloadLocked(chunk *chunkRecord) {
	for ticketID, ticket := range s.tickets {
		if ticket.ChunkID == chunk.id {
			delete(s.tickets, ticketID)
		}
	}
	chunk.state = ChunkNotResident
	chunk.generation++
}

// targetGeneration returns the residency generation an admission should bind
// to: the first ever load opens generation 1; a reload after a completed
// unload reuses the generation the unload advanced to.
func targetGeneration(chunk *chunkRecord) int {
	if chunk.generation == 0 {
		return 1
	}
	return chunk.generation
}

// validateSnapshot checks the structural and invariant sanity of a decoded
// snapshot before it is allowed to replace live state.
func validateSnapshot(document *snapshotDocument) error {
	if document.Frame < 0 || document.NextTicketID < 0 {
		return ErrBadSnapshot
	}

	chunkIDs := make(map[string]struct{}, len(document.Chunks))
	for _, chunk := range document.Chunks {
		if chunk.ID == "" || chunk.SizeBytes <= 0 || chunk.Generation < 0 {
			return ErrBadSnapshot
		}
		switch chunk.State {
		case ChunkNotResident, ChunkResidentState, ChunkUnloadPendingState:
		default:
			return ErrBadSnapshot
		}
		if _, duplicate := chunkIDs[chunk.ID]; duplicate {
			return ErrBadSnapshot
		}
		chunkIDs[chunk.ID] = struct{}{}
	}

	ticketIDs := make(map[int64]struct{}, len(document.Tickets))
	for _, ticket := range document.Tickets {
		if ticket.TicketID <= 0 || ticket.ChunkID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := ticketIDs[ticket.TicketID]; duplicate {
			return ErrBadSnapshot
		}
		ticketIDs[ticket.TicketID] = struct{}{}

		chunk, found := findSnapshotChunk(document.Chunks, ticket.ChunkID)
		if !found {
			return ErrBadSnapshot
		}
		if _, valid := validHolders[ticket.Holder]; !valid {
			return ErrBadSnapshot
		}
		if ticket.Generation != chunk.Generation {
			return ErrBadSnapshot
		}
	}

	requestSeqs := make(map[int64]struct{}, len(document.Pending))
	for _, request := range document.Pending {
		if request.ChunkID == "" || request.Priority < 0 || request.Seq <= 0 {
			return ErrBadSnapshot
		}
		if _, known := chunkIDs[request.ChunkID]; !known {
			return ErrBadSnapshot
		}
		if _, duplicate := requestSeqs[request.Seq]; duplicate {
			return ErrBadSnapshot
		}
		requestSeqs[request.Seq] = struct{}{}
	}

	for _, seq := range document.UsedSeqs {
		if seq <= 0 {
			return ErrBadSnapshot
		}
	}
	return nil
}

func findSnapshotChunk(chunks []snapshotChunk, id string) (snapshotChunk, bool) {
	for _, chunk := range chunks {
		if chunk.ID == id {
			return chunk, true
		}
	}
	return snapshotChunk{}, false
}
