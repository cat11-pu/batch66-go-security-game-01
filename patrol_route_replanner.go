package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// PatrolRouteReplanner owns visibility edges, per-agent route generations,
// walked prefixes and the waypoint skip ledger.
type PatrolRouteReplanner struct {
	cfg PatrolConfig
	mu  sync.Mutex
}

// NewPatrolRouteReplanner builds an empty replanner with the given bounds.
func NewPatrolRouteReplanner(cfg PatrolConfig) *PatrolRouteReplanner {
	return &PatrolRouteReplanner{cfg: cfg}
}

// Config returns the limits the replanner was built with.
func (r *PatrolRouteReplanner) Config() PatrolConfig {
	return r.cfg
}

// AddEdge registers an undirected patrol edge. Re-registering it succeeds.
func (r *PatrolRouteReplanner) AddEdge(a, b string) error {
	return errNotImplemented
}

// SetEdgeVisible changes the visibility of a registered edge and marks only
// the agents whose unwalked segments cross it.
func (r *PatrolRouteReplanner) SetEdgeVisible(a, b string, visible bool) error {
	return errNotImplemented
}

// PublishRoute installs the waypoint list of one agent and starts generation 1.
func (r *PatrolRouteReplanner) PublishRoute(agentID string, waypoints []string) (int, error) {
	return 0, errNotImplemented
}

// Replan expands the unwalked suffix from the current node by at most the
// per-frame budget.
func (r *PatrolRouteReplanner) Replan(agentID string) (ReplanResult, error) {
	return ReplanResult{}, errNotImplemented
}

// SubmitExpansion accepts external expansion nodes for the current generation
// only.
func (r *PatrolRouteReplanner) SubmitExpansion(agentID string, generation int, nodes []string) error {
	return errNotImplemented
}

// PublishPlan installs the ready plan of the current generation and advances
// the route generation.
func (r *PatrolRouteReplanner) PublishPlan(agentID string, generation int) error {
	return errNotImplemented
}

// UpdateWaypoint replaces one unwalked waypoint of the current generation.
func (r *PatrolRouteReplanner) UpdateWaypoint(agentID string, generation int, index int, waypoint string) error {
	return errNotImplemented
}

// Advance moves the agent one node along the published path.
func (r *PatrolRouteReplanner) Advance(agentID string) (PatrolProgress, error) {
	return PatrolProgress{}, errNotImplemented
}

// Linger reports one frame of lingering at the current waypoint and drives the
// side-step and abandonment decisions.
func (r *PatrolRouteReplanner) Linger(agentID string) (LingerResult, error) {
	return LingerResult{}, errNotImplemented
}

// Progress returns the current externally visible agent state.
func (r *PatrolRouteReplanner) Progress(agentID string) (PatrolProgress, error) {
	return PatrolProgress{}, errNotImplemented
}

// Stats reports agent, generation, dirty and skip counters.
func (r *PatrolRouteReplanner) Stats() PatrolStats {
	return PatrolStats{}
}

// Snapshot exports edges, generations, prefixes, pending expansions and the
// skip ledger.
func (r *PatrolRouteReplanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole replanner state from a snapshot.
func (r *PatrolRouteReplanner) Restore(data []byte) error {
	return errNotImplemented
}
