package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering edges, publishing route generations and
// advancing patrol agents.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrUnknownEdge     = errors.New("edge unknown")
	ErrUnknownAgent    = errors.New("agent unknown")
	ErrStaleGeneration = errors.New("route generation is stale")
	ErrWalkedPrefix    = errors.New("waypoint belongs to the walked prefix")
	ErrExpandBudget    = errors.New("expansion exceeds the frame budget")
	ErrPlanIncomplete  = errors.New("plan is not ready for publishing")
	ErrRouteComplete   = errors.New("route already complete")
	ErrAbandonBudget   = errors.New("waypoint abandonment budget exhausted")
	ErrBadSnapshot     = errors.New("malformed patrol snapshot")
)

// PatrolConfig carries the per-frame expansion budget, the linger threshold,
// the side-step probe bound per waypoint and the abandonment bound per agent.
type PatrolConfig struct {
	ExpandBudget int
	LingerFrames int
	MaxSideSteps int
	MaxAbandons  int
}

// ReplanResult reports one bounded replanning step.
type ReplanResult struct {
	Generation int
	Status     string
	Expanded   int
	Remaining  int
}

// PatrolProgress is the externally visible state of one patrol agent.
type PatrolProgress struct {
	AgentID       string
	Generation    int
	CurrentNode   string
	WaypointIndex int
	Visited       []string
	Path          []string
	Complete      bool
}

// LingerResult reports one waypoint linger decision.
type LingerResult struct {
	AgentID   string
	Waypoint  string
	Status    string
	SideSteps int
	Abandoned int
}

// PatrolStats reports route, dirty, side-step and abandonment counters.
type PatrolStats struct {
	Agents             int
	Generations        int
	DirtyAgents        int
	SideSteps          int
	AbandonedWaypoints int
	SkippedWaypoints   int
}

const (
	snapshotMagic   = "gsb-batch66-go-game-dev-17/patrol-route-replanner"
	snapshotVersion = 1

	statusExpanding = "expanding"
	statusReady     = "ready"
	statusNoPath    = "no_path"
	statusWaiting   = "waiting"
	statusSideStep  = "side_step"
	statusAbandoned = "abandoned"
)

// bfsSearch is the resumable, frame-sliced breadth-first expansion for one
// active leg of one agent. Successors are visited in lexicographic order so
// that the same graph and budget produce identical frame results.
type bfsSearch struct {
	Start  string            `json:"start"`
	Target string            `json:"target"`
	Queue  []string          `json:"queue"`
	Seen   map[string]bool   `json:"seen"`
	Parent map[string]string `json:"parent"`
	Done   bool              `json:"done"`
	Status string            `json:"status"`
	Path   []string          `json:"path"`
}

// agentState holds the mutable route state of one patrol agent. Walked prefix
// and current node are only changed by PublishRoute (initialisation), Advance
// (along a published plan) or Restore; replanning and linger decisions only
// replace the unwalked suffix and the skip ledger.
type agentState struct {
	ID           string          `json:"id"`
	Waypoints    []string        `json:"waypoints"`
	Visited      []string        `json:"visited"`
	Current      string          `json:"current"`
	Anchor       int             `json:"anchor"`
	Generation   int             `json:"generation"`
	Dirty        bool            `json:"dirty"`
	Path         []string        `json:"path"`
	PendingPath  []string        `json:"pending_path"`
	PendingReady bool            `json:"pending_ready"`
	Batches      [][]string      `json:"batches"`
	Search       *bfsSearch      `json:"search,omitempty"`
	Skipped      []string        `json:"skipped"`
	Abandoned    map[string]bool `json:"abandoned"`
	AbandonCount int             `json:"abandon_count"`
	LingerFrame  int             `json:"linger_frame"`
	SideCount    int             `json:"side_count"`
}

// snapshotEdge is one registered undirected edge and its visibility.
type snapshotEdge struct {
	A       string `json:"a"`
	B       string `json:"b"`
	Visible bool   `json:"visible"`
}

// snapshotDoc is the versioned, self-describing snapshot envelope.
type snapshotDoc struct {
	Magic          string         `json:"magic"`
	Version        int            `json:"version"`
	Edges          []snapshotEdge `json:"edges"`
	Agents         []*agentState  `json:"agents"`
	TotalSideSteps int            `json:"total_side_steps"`
}

// PatrolRouteReplanner owns visibility edges, per-agent route generations,
// walked prefixes and the waypoint skip ledger.
type PatrolRouteReplanner struct {
	cfg    PatrolConfig
	mu     sync.Mutex
	vis    map[[2]string]bool
	adj    map[string]map[string]struct{}
	agents map[string]*agentState

	totalSideSteps int
}

// NewPatrolRouteReplanner builds an empty replanner with the given bounds.
func NewPatrolRouteReplanner(cfg PatrolConfig) *PatrolRouteReplanner {
	return &PatrolRouteReplanner{
		cfg:    cfg,
		vis:    make(map[[2]string]bool),
		adj:    make(map[string]map[string]struct{}),
		agents: make(map[string]*agentState),
	}
}

// Config returns the limits the replanner was built with.
func (r *PatrolRouteReplanner) Config() PatrolConfig {
	return r.cfg
}

func canonicalEdge(a, b string) [2]string {
	if a > b {
		return [2]string{b, a}
	}
	return [2]string{a, b}
}

func isBlankID(s string) bool {
	return strings.TrimSpace(s) == ""
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func addAdjacency(adj map[string]map[string]struct{}, a, b string) {
	if adj[a] == nil {
		adj[a] = make(map[string]struct{})
	}
	if adj[b] == nil {
		adj[b] = make(map[string]struct{})
	}
	adj[a][b] = struct{}{}
	adj[b][a] = struct{}{}
}

// AddEdge registers an undirected patrol edge. Re-registering it succeeds and
// leaves its current visibility untouched.
func (r *PatrolRouteReplanner) AddEdge(a, b string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlankID(a) || isBlankID(b) || a == b {
		return ErrInvalidRequest
	}
	key := canonicalEdge(a, b)
	if _, known := r.vis[key]; !known {
		r.vis[key] = true
		addAdjacency(r.adj, key[0], key[1])
	}
	return nil
}

// SetEdgeVisible changes the visibility of a registered edge and marks only
// the agents whose unwalked segment structurally crosses it. Unknown edges
// return ErrUnknownEdge and never touch route state.
func (r *PatrolRouteReplanner) SetEdgeVisible(a, b string, visible bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlankID(a) || isBlankID(b) {
		return ErrUnknownEdge
	}
	key := canonicalEdge(a, b)
	previous, known := r.vis[key]
	if !known {
		return ErrUnknownEdge
	}
	if previous == visible {
		return nil
	}
	r.vis[key] = visible

	for _, agent := range r.agents {
		if !r.edgeCrossesUnwalked(agent, key) {
			continue
		}
		agent.Dirty = true
		// Drop the partial expansion and any unpublished ready path built on
		// the previous topology so two batches can never be spliced together.
		agent.Search = nil
		agent.PendingPath = nil
		agent.PendingReady = false
	}
	return nil
}

// edgeCrossesUnwalked reports whether key belongs to the agent's remaining
// itinerary: the concrete published chain, the active expansion tree, or any
// route between the remaining waypoint legs in the registered graph.
func (r *PatrolRouteReplanner) edgeCrossesUnwalked(agent *agentState, key [2]string) bool {
	chain := make([]string, 0, len(agent.Path)+1)
	chain = append(chain, agent.Current)
	chain = append(chain, agent.Path...)
	for i := 0; i+1 < len(chain); i++ {
		if canonicalEdge(chain[i], chain[i+1]) == key {
			return true
		}
	}

	if agent.Search != nil {
		for node, parent := range agent.Search.Parent {
			if parent != "" && canonicalEdge(parent, node) == key {
				return true
			}
		}
	}

	if agent.Anchor >= len(agent.Waypoints) {
		return false
	}

	legs := make([][2]string, 0, len(agent.Waypoints)-agent.Anchor+1)
	legs = append(legs, [2]string{agent.Current, agent.Waypoints[agent.Anchor]})
	for i := agent.Anchor; i+1 < len(agent.Waypoints); i++ {
		legs = append(legs, [2]string{agent.Waypoints[i], agent.Waypoints[i+1]})
	}
	for _, leg := range legs {
		if r.edgeLiesOnPath(leg[0], leg[1], key) {
			return true
		}
	}
	return false
}

// connectedAvoidingEdge reports whether start and goal are connected using
// registered edges other than key.
func (r *PatrolRouteReplanner) connectedAvoidingEdge(start, goal string, key [2]string) bool {
	if start == goal {
		return true
	}
	seen := map[string]bool{start: true}
	queue := []string{start}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		if u == goal {
			return true
		}
		for v := range r.adj[u] {
			if canonicalEdge(u, v) == key {
				continue
			}
			if !seen[v] {
				seen[v] = true
				queue = append(queue, v)
			}
		}
	}
	return false
}

// edgeLiesOnPath reports whether key is part of some simple path from x to y
// in the registered undirected graph.
func (r *PatrolRouteReplanner) edgeLiesOnPath(x, y string, key [2]string) bool {
	u, v := key[0], key[1]
	firstOrientation := r.connectedAvoidingEdge(x, u, key) && r.connectedAvoidingEdge(v, y, key)
	secondOrientation := r.connectedAvoidingEdge(x, v, key) && r.connectedAvoidingEdge(u, y, key)
	return firstOrientation || secondOrientation
}

// PublishRoute installs the waypoint list of one agent and starts (or
// monotonically advances) its route generation. The first waypoint becomes
// the fixed current node and the sole entry of the walked prefix.
func (r *PatrolRouteReplanner) PublishRoute(agentID string, waypoints []string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlankID(agentID) {
		return 0, ErrInvalidRequest
	}
	if len(waypoints) < 2 {
		return 0, ErrInvalidRequest
	}
	for _, waypoint := range waypoints {
		if isBlankID(waypoint) {
			return 0, ErrInvalidRequest
		}
	}

	agent, exists := r.agents[agentID]
	if !exists {
		agent = &agentState{
			ID:        agentID,
			Abandoned: make(map[string]bool),
		}
		r.agents[agentID] = agent
	}

	agent.Generation++
	agent.Waypoints = cloneStrings(waypoints)
	agent.Current = agent.Waypoints[0]
	agent.Visited = []string{agent.Waypoints[0]}
	agent.Anchor = 1
	agent.Dirty = true
	agent.Path = nil
	agent.PendingPath = nil
	agent.PendingReady = false
	agent.Batches = nil
	agent.Search = nil
	agent.LingerFrame = 0
	agent.SideCount = 0
	if agent.Abandoned == nil {
		agent.Abandoned = make(map[string]bool)
	}
	return agent.Generation, nil
}

func (r *PatrolRouteReplanner) visibleNeighbors(u string) []string {
	registered := r.adj[u]
	neighbors := make([]string, 0, len(registered))
	for v := range registered {
		if r.vis[canonicalEdge(u, v)] {
			neighbors = append(neighbors, v)
		}
	}
	sort.Strings(neighbors)
	return neighbors
}

func newSearch(start, target string) *bfsSearch {
	return &bfsSearch{
		Start:  start,
		Target: target,
		Queue:  []string{start},
		Seen:   map[string]bool{start: true},
		Parent: map[string]string{},
	}
}

// reconstructSuffix returns the path nodes after start up to target, built
// from the BFS parent pointers.
func reconstructSuffix(parent map[string]string, start, target string) []string {
	reversed := make([]string, 0)
	current := target
	for current != start {
		reversed = append(reversed, current)
		parentNode, ok := parent[current]
		if !ok {
			return nil
		}
		current = parentNode
	}
	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}
	return reversed
}

// Replan expands the unwalked suffix from the current node toward the active
// target by at most the per-frame budget. The search frontier persists across
// calls so a route may be planned over several frames. The generation is
// never changed here.
func (r *PatrolRouteReplanner) Replan(agentID string) (ReplanResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	agent := r.agents[agentID]
	if agent == nil {
		return ReplanResult{}, ErrUnknownAgent
	}
	if agent.Anchor >= len(agent.Waypoints) {
		return ReplanResult{Generation: agent.Generation}, ErrRouteComplete
	}

	target := agent.Waypoints[agent.Anchor]
	if agent.Search == nil || agent.Search.Start != agent.Current || agent.Search.Target != target {
		agent.Search = newSearch(agent.Current, target)
	}
	search := agent.Search

	if search.Done {
		return ReplanResult{
			Generation: agent.Generation,
			Status:     search.Status,
			Expanded:   0,
			Remaining:  0,
		}, nil
	}

	budget := r.cfg.ExpandBudget
	if budget < 0 {
		budget = 0
	}

	if agent.Current == target {
		search.Done = true
		search.Status = statusReady
		search.Path = []string{}
		agent.PendingPath = []string{}
		agent.PendingReady = true
		return ReplanResult{
			Generation: agent.Generation,
			Status:     statusReady,
			Expanded:   0,
			Remaining:  budget,
		}, nil
	}

	expanded := 0
	for expanded < budget && len(search.Queue) > 0 {
		u := search.Queue[0]
		search.Queue = search.Queue[1:]
		expanded++

		for _, v := range r.visibleNeighbors(u) {
			if search.Seen[v] {
				continue
			}
			search.Seen[v] = true
			search.Parent[v] = u

			if v == target {
				search.Done = true
				search.Status = statusReady
				search.Path = reconstructSuffix(search.Parent, agent.Current, target)
				agent.PendingPath = search.Path
				agent.PendingReady = true
				return ReplanResult{
					Generation: agent.Generation,
					Status:     statusReady,
					Expanded:   expanded,
					Remaining:  budget - expanded,
				}, nil
			}
			search.Queue = append(search.Queue, v)
		}
	}

	if len(search.Queue) == 0 {
		search.Done = true
		search.Status = statusNoPath
		search.Path = nil
		agent.PendingPath = nil
		agent.PendingReady = false
		return ReplanResult{
			Generation: agent.Generation,
			Status:     statusNoPath,
			Expanded:   expanded,
			Remaining:  0,
		}, nil
	}

	return ReplanResult{
		Generation: agent.Generation,
		Status:     statusExpanding,
		Expanded:   expanded,
		Remaining:  budget - expanded,
	}, nil
}

// SubmitExpansion accepts one externally produced expansion frame for the
// agent's current generation. Stale generations, over-budget batches and
// batches touching the walked prefix are rejected without writing state.
func (r *PatrolRouteReplanner) SubmitExpansion(agentID string, generation int, nodes []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	agent := r.agents[agentID]
	if agent == nil {
		return ErrUnknownAgent
	}
	if generation != agent.Generation {
		return ErrStaleGeneration
	}
	if len(nodes) > r.cfg.ExpandBudget {
		return ErrExpandBudget
	}
	for _, node := range nodes {
		for _, walked := range agent.Visited {
			if node == walked {
				return ErrWalkedPrefix
			}
		}
	}
	if len(nodes) == 0 {
		return nil
	}

	batch := cloneStrings(nodes)
	agent.Batches = append(agent.Batches, batch)
	return nil
}

// PublishPlan installs the ready path of the current generation and advances
// the route generation. Stale or incomplete requests change nothing.
func (r *PatrolRouteReplanner) PublishPlan(agentID string, generation int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	agent := r.agents[agentID]
	if agent == nil {
		return ErrUnknownAgent
	}
	if generation != agent.Generation {
		return ErrStaleGeneration
	}
	if !agent.PendingReady || !pendingPathReachesTarget(agent) {
		return ErrPlanIncomplete
	}

	agent.Path = cloneStrings(agent.PendingPath)
	agent.PendingPath = nil
	agent.PendingReady = false
	agent.Search = nil
	agent.Batches = nil
	agent.Dirty = false
	agent.Generation++
	return nil
}

func pendingPathReachesTarget(agent *agentState) bool {
	if agent.Anchor >= len(agent.Waypoints) {
		return false
	}
	target := agent.Waypoints[agent.Anchor]
	if len(agent.PendingPath) == 0 {
		return agent.Current == target
	}
	return agent.PendingPath[len(agent.PendingPath)-1] == target
}

// UpdateWaypoint replaces one unwalked waypoint of the current generation.
// Generation, range and walked-prefix checks all reject without mutation.
func (r *PatrolRouteReplanner) UpdateWaypoint(agentID string, generation int, index int, waypoint string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	agent := r.agents[agentID]
	if agent == nil {
		return ErrUnknownAgent
	}
	if generation != agent.Generation {
		return ErrStaleGeneration
	}
	if index < 0 || index >= len(agent.Waypoints) {
		return ErrInvalidRequest
	}
	if index < len(agent.Visited) {
		return ErrWalkedPrefix
	}
	if isBlankID(waypoint) {
		return ErrInvalidRequest
	}

	agent.Waypoints[index] = waypoint
	if index == agent.Anchor {
		// The active target moved; the plan and partial search for the old
		// target belong to the replaced unwalked segment and are discarded.
		agent.Path = nil
		agent.PendingPath = nil
		agent.PendingReady = false
		agent.Search = nil
		agent.LingerFrame = 0
		agent.SideCount = 0
		agent.Dirty = true
	}
	return nil
}

func agentProgress(agent *agentState) PatrolProgress {
	return PatrolProgress{
		AgentID:       agent.ID,
		Generation:    agent.Generation,
		CurrentNode:   agent.Current,
		WaypointIndex: agent.Anchor,
		Visited:       cloneStrings(agent.Visited),
		Path:          cloneStrings(agent.Path),
		Complete:      agent.Anchor >= len(agent.Waypoints),
	}
}

// Advance moves the agent one node along the published path. Reaching the
// active target waypoint appends it to the walked prefix and advances the
// anchor to the next waypoint.
func (r *PatrolRouteReplanner) Advance(agentID string) (PatrolProgress, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	agent := r.agents[agentID]
	if agent == nil {
		return PatrolProgress{}, ErrUnknownAgent
	}
	if agent.Anchor >= len(agent.Waypoints) {
		return PatrolProgress{}, ErrRouteComplete
	}

	target := agent.Waypoints[agent.Anchor]
	if len(agent.Path) == 0 {
		if agent.Current != target {
			return PatrolProgress{}, ErrPlanIncomplete
		}
		// Zero-length leg: the current node is already the target waypoint.
		agent.Visited = append(agent.Visited, target)
		agent.Anchor++
		agent.Dirty = true
		agent.LingerFrame = 0
		agent.SideCount = 0
		return agentProgress(agent), nil
	}

	next := agent.Path[0]
	agent.Path = agent.Path[1:]
	agent.Current = next

	if next == target {
		agent.Visited = append(agent.Visited, target)
		agent.Anchor++
		agent.Path = nil
		agent.PendingPath = nil
		agent.PendingReady = false
		agent.Search = nil
		agent.Dirty = true
		agent.LingerFrame = 0
		agent.SideCount = 0
	}
	return agentProgress(agent), nil
}

// Linger advances one linger frame at the active waypoint. While the cumulative
// linger count stays within LingerFrames it reports waiting; afterwards it
// spends side-step probes up to MaxSideSteps and finally abandons the
// unreachable waypoint once, moving the anchor to the next waypoint.
func (r *PatrolRouteReplanner) Linger(agentID string) (LingerResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	agent := r.agents[agentID]
	if agent == nil {
		return LingerResult{}, ErrUnknownAgent
	}
	if agent.Anchor >= len(agent.Waypoints) {
		return LingerResult{}, ErrRouteComplete
	}

	target := agent.Waypoints[agent.Anchor]
	result := LingerResult{
		AgentID:   agent.ID,
		Waypoint:  target,
		SideSteps: agent.SideCount,
		Abandoned: agent.AbandonCount,
	}

	agent.LingerFrame++
	if agent.LingerFrame <= r.cfg.LingerFrames {
		result.Status = statusWaiting
		return result, nil
	}

	if agent.SideCount < r.cfg.MaxSideSteps {
		agent.SideCount++
		r.totalSideSteps++
		result.Status = statusSideStep
		result.SideSteps = agent.SideCount
		result.Abandoned = agent.AbandonCount
		return result, nil
	}

	// The waypoint was already written to the skip ledger: never record it a
	// second time. Post-abandon lingering can only spend side-step probes.
	if agent.Abandoned[target] {
		result.Status = statusSideStep
		result.SideSteps = agent.SideCount
		return result, nil
	}

	if agent.AbandonCount >= r.cfg.MaxAbandons {
		return LingerResult{}, ErrAbandonBudget
	}

	sideStepsUsed := agent.SideCount
	agent.Abandoned[target] = true
	agent.AbandonCount++
	agent.Skipped = append(agent.Skipped, target)
	agent.Anchor++

	agent.LingerFrame = 0
	agent.SideCount = 0
	agent.Path = nil
	agent.PendingPath = nil
	agent.PendingReady = false
	agent.Search = nil
	agent.Dirty = true

	result.Status = statusAbandoned
	result.SideSteps = sideStepsUsed
	result.Abandoned = agent.AbandonCount
	return result, nil
}

// Progress returns the current externally visible agent state.
func (r *PatrolRouteReplanner) Progress(agentID string) (PatrolProgress, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	agent := r.agents[agentID]
	if agent == nil {
		return PatrolProgress{}, ErrUnknownAgent
	}
	return agentProgress(agent), nil
}

// Stats reports agent, generation, dirty and skip counters.
func (r *PatrolRouteReplanner) Stats() PatrolStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := PatrolStats{
		Agents:    len(r.agents),
		SideSteps: r.totalSideSteps,
	}
	for _, agent := range r.agents {
		stats.Generations += agent.Generation
		if agent.Dirty {
			stats.DirtyAgents++
		}
		stats.AbandonedWaypoints += agent.AbandonCount
		stats.SkippedWaypoints += len(agent.Skipped)
	}
	return stats
}

// Snapshot exports edges, generations, prefixes, pending expansions and the
// skip ledger as a versioned JSON payload.
func (r *PatrolRouteReplanner) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	doc := snapshotDoc{
		Magic:          snapshotMagic,
		Version:        snapshotVersion,
		TotalSideSteps: r.totalSideSteps,
		Edges:          make([]snapshotEdge, 0, len(r.vis)),
		Agents:         make([]*agentState, 0, len(r.agents)),
	}
	for key, visible := range r.vis {
		doc.Edges = append(doc.Edges, snapshotEdge{A: key[0], B: key[1], Visible: visible})
	}
	sort.Slice(doc.Edges, func(i, j int) bool {
		if doc.Edges[i].A != doc.Edges[j].A {
			return doc.Edges[i].A < doc.Edges[j].A
		}
		return doc.Edges[i].B < doc.Edges[j].B
	})
	for _, agent := range r.agents {
		doc.Agents = append(doc.Agents, agent)
	}
	sort.Slice(doc.Agents, func(i, j int) bool {
		return doc.Agents[i].ID < doc.Agents[j].ID
	})

	return json.Marshal(doc)
}

// Restore replaces the whole replanner state from a snapshot. Empty or
// unrecognised payloads return ErrBadSnapshot and leave the current state
// untouched. The construction-time config is preserved.
func (r *PatrolRouteReplanner) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Magic != snapshotMagic || doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&doc); err != nil {
		return ErrBadSnapshot
	}

	vis := make(map[[2]string]bool, len(doc.Edges))
	adj := make(map[string]map[string]struct{})
	for _, edge := range doc.Edges {
		key := canonicalEdge(edge.A, edge.B)
		vis[key] = edge.Visible
		addAdjacency(adj, key[0], key[1])
	}

	agents := make(map[string]*agentState, len(doc.Agents))
	for _, agent := range doc.Agents {
		if agent.Abandoned == nil {
			agent.Abandoned = make(map[string]bool)
		}
		if agent.Visited == nil {
			agent.Visited = []string{}
		}
		if agent.Waypoints == nil {
			agent.Waypoints = []string{}
		}
		if agent.Path == nil {
			agent.Path = []string{}
		}
		if agent.PendingPath == nil {
			agent.PendingPath = []string{}
		}
		if agent.Batches == nil {
			agent.Batches = [][]string{}
		}
		if agent.Skipped == nil {
			agent.Skipped = []string{}
		}
		agents[agent.ID] = agent
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.vis = vis
	r.adj = adj
	r.agents = agents
	r.totalSideSteps = doc.TotalSideSteps
	return nil
}

func validateSnapshot(doc *snapshotDoc) error {
	for _, edge := range doc.Edges {
		if isBlankID(edge.A) || isBlankID(edge.B) || edge.A == edge.B {
			return ErrBadSnapshot
		}
	}
	seenAgents := make(map[string]bool, len(doc.Agents))
	for _, agent := range doc.Agents {
		if agent == nil || isBlankID(agent.ID) {
			return ErrBadSnapshot
		}
		if seenAgents[agent.ID] {
			return ErrBadSnapshot
		}
		seenAgents[agent.ID] = true
		if len(agent.Waypoints) < 2 {
			return ErrBadSnapshot
		}
		for _, waypoint := range agent.Waypoints {
			if isBlankID(waypoint) {
				return ErrBadSnapshot
			}
		}
		if agent.Anchor < 1 || agent.Anchor > len(agent.Waypoints) {
			return ErrBadSnapshot
		}
		if agent.Generation < 1 {
			return ErrBadSnapshot
		}
	}
	return nil
}
