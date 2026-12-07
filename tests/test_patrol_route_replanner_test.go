package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch66-go-game-dev-17"
)

func newPatrolReplanner(expandBudget int) *impl.PatrolRouteReplanner {
	return impl.NewPatrolRouteReplanner(impl.PatrolConfig{
		ExpandBudget: expandBudget,
		LingerFrames: 2,
		MaxSideSteps: 1,
		MaxAbandons:  2,
	})
}

func mustAddPatrolEdge(t *testing.T, r *impl.PatrolRouteReplanner, a, b string) {
	t.Helper()
	if err := r.AddEdge(a, b); err != nil {
		t.Fatalf("AddEdge(%q, %q) failed: %v", a, b, err)
	}
}

func mustPublishPatrolRoute(t *testing.T, r *impl.PatrolRouteReplanner, agentID string, waypoints ...string) int {
	t.Helper()
	generation, err := r.PublishRoute(agentID, waypoints)
	if err != nil {
		t.Fatalf("PublishRoute(%q) failed: %v", agentID, err)
	}
	return generation
}

func mustReplanReady(t *testing.T, r *impl.PatrolRouteReplanner, agentID string) impl.ReplanResult {
	t.Helper()
	var last impl.ReplanResult
	for i := 0; i < 32; i++ {
		result, err := r.Replan(agentID)
		if err != nil {
			t.Fatalf("Replan(%q) failed: %v", agentID, err)
		}
		last = result
		if result.Status == "ready" {
			return result
		}
		if result.Status != "expanding" {
			t.Fatalf("Replan status = %q, want expanding or ready", result.Status)
		}
	}
	t.Fatalf("Replan did not become ready after 32 steps")
	return last
}

func mustPublishPatrolPlan(t *testing.T, r *impl.PatrolRouteReplanner, agentID string, generation int) {
	t.Helper()
	if err := r.PublishPlan(agentID, generation); err != nil {
		t.Fatalf("PublishPlan(%q, %d) failed: %v", agentID, generation, err)
	}
}

func mustProgress(t *testing.T, r *impl.PatrolRouteReplanner, agentID string) impl.PatrolProgress {
	t.Helper()
	progress, err := r.Progress(agentID)
	if err != nil {
		t.Fatalf("Progress(%q) failed: %v", agentID, err)
	}
	return progress
}

func TestAddEdgeValidatesAndRejectsDuplicates(t *testing.T) {
	r := newPatrolReplanner(4)
	if err := r.AddEdge("", "b"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank endpoint error = %v, want ErrInvalidRequest", err)
	}
	if err := r.AddEdge("a", "a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("self loop error = %v, want ErrInvalidRequest", err)
	}
	mustAddPatrolEdge(t, r, "a", "b")
	if err := r.AddEdge("b", "a"); err != nil {
		t.Fatalf("duplicate undirected edge failed: %v", err)
	}
	if err := r.SetEdgeVisible("a", "c", true); !errors.Is(err, impl.ErrUnknownEdge) {
		t.Fatalf("unknown edge visibility error = %v, want ErrUnknownEdge", err)
	}
	if err := r.SetEdgeVisible("a", "b", true); err != nil {
		t.Fatalf("known edge visibility failed: %v", err)
	}
}

func TestPublishRouteValidatesWaypoints(t *testing.T) {
	r := newPatrolReplanner(4)
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	if _, err := r.PublishRoute("", []string{"a", "c"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank agent error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.PublishRoute("agent", []string{"a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("single waypoint error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.PublishRoute("agent", []string{"a", " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank waypoint error = %v, want ErrInvalidRequest", err)
	}
	if stats := r.Stats(); stats.Agents != 0 {
		t.Fatalf("agents after rejected routes = %d, want 0", stats.Agents)
	}
}

func TestPublishRouteStartsAtGenerationOne(t *testing.T) {
	r := newPatrolReplanner(4)
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	if generation := mustPublishPatrolRoute(t, r, "agent", "a", "c"); generation != 1 {
		t.Fatalf("published generation = %d, want 1", generation)
	}
	progress := mustProgress(t, r, "agent")
	if progress.Generation != 1 || progress.CurrentNode != "a" || progress.WaypointIndex != 1 {
		t.Fatalf("progress = %+v, want generation 1 at a targeting the second waypoint", progress)
	}
	if !reflect.DeepEqual(progress.Visited, []string{"a"}) {
		t.Fatalf("visited prefix = %v, want [a]", progress.Visited)
	}
	stats := r.Stats()
	if stats.Agents != 1 || stats.Generations != 1 || stats.DirtyAgents != 1 {
		t.Fatalf("stats after route = %+v, want one dirty agent at generation 1", stats)
	}
}

func TestReplanExpandsWithinBudget(t *testing.T) {
	r := newPatrolReplanner(1)
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	mustPublishPatrolRoute(t, r, "agent", "a", "c")
	first, err := r.Replan("agent")
	if err != nil {
		t.Fatalf("first Replan failed: %v", err)
	}
	if first.Expanded != 1 || first.Status != "expanding" || first.Generation != 1 {
		t.Fatalf("first replan = %+v, want one expansion still expanding at generation 1", first)
	}
	second, err := r.Replan("agent")
	if err != nil {
		t.Fatalf("second Replan failed: %v", err)
	}
	if second.Expanded != 1 || second.Status != "ready" || second.Generation != 1 {
		t.Fatalf("second replan = %+v, want one expansion reaching the target", second)
	}
}

func TestReplanReachesTargetAndPublishAdvancesGeneration(t *testing.T) {
	r := newPatrolReplanner(8)
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	mustPublishPatrolRoute(t, r, "agent", "a", "c")
	ready := mustReplanReady(t, r, "agent")
	if ready.Generation != 1 {
		t.Fatalf("ready generation = %d, want 1", ready.Generation)
	}
	mustPublishPatrolPlan(t, r, "agent", 1)
	progress := mustProgress(t, r, "agent")
	if progress.Generation != 2 {
		t.Fatalf("generation after publish = %d, want 2", progress.Generation)
	}
	if !reflect.DeepEqual(progress.Path, []string{"b", "c"}) {
		t.Fatalf("published path = %v, want [b c]", progress.Path)
	}
	if stats := r.Stats(); stats.Generations != 2 {
		t.Fatalf("total generations = %d, want 2", stats.Generations)
	}
}

func TestPublishPlanRequiresReadyPlan(t *testing.T) {
	r := newPatrolReplanner(1)
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	mustPublishPatrolRoute(t, r, "agent", "a", "c")
	if err := r.PublishPlan("agent", 1); !errors.Is(err, impl.ErrPlanIncomplete) {
		t.Fatalf("publish before replan error = %v, want ErrPlanIncomplete", err)
	}
	if progress := mustProgress(t, r, "agent"); progress.Generation != 1 {
		t.Fatalf("generation after incomplete publish = %d, want 1", progress.Generation)
	}
	if _, err := r.Replan("agent"); err != nil {
		t.Fatalf("Replan failed: %v", err)
	}
	if err := r.PublishPlan("agent", 1); !errors.Is(err, impl.ErrPlanIncomplete) {
		t.Fatalf("publish after partial replan error = %v, want ErrPlanIncomplete", err)
	}
}

func TestPublishPlanRejectsStaleGeneration(t *testing.T) {
	r := newPatrolReplanner(8)
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	mustPublishPatrolRoute(t, r, "agent", "a", "c")
	mustReplanReady(t, r, "agent")
	mustPublishPatrolPlan(t, r, "agent", 1)
	if err := r.PublishPlan("agent", 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale publish error = %v, want ErrStaleGeneration", err)
	}
	if progress := mustProgress(t, r, "agent"); progress.Generation != 2 {
		t.Fatalf("generation after stale publish = %d, want 2", progress.Generation)
	}
	if stats := r.Stats(); stats.Generations != 2 {
		t.Fatalf("total generations = %d, want 2", stats.Generations)
	}
}

func TestSubmitExpansionRejectsStaleGeneration(t *testing.T) {
	r := newPatrolReplanner(1)
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	mustPublishPatrolRoute(t, r, "agent", "a", "c")
	mustReplanReady(t, r, "agent")
	mustPublishPatrolPlan(t, r, "agent", 1)
	if err := r.SubmitExpansion("agent", 1, []string{"b"}); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale expansion error = %v, want ErrStaleGeneration", err)
	}
	if err := r.SubmitExpansion("agent", 2, []string{"b", "c"}); !errors.Is(err, impl.ErrExpandBudget) {
		t.Fatalf("over budget expansion error = %v, want ErrExpandBudget", err)
	}
}

func TestUpdateWaypointRejectsWalkedPrefix(t *testing.T) {
	r := newPatrolReplanner(4)
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	mustPublishPatrolRoute(t, r, "agent", "a", "c")
	if err := r.UpdateWaypoint("agent", 1, 0, "b"); !errors.Is(err, impl.ErrWalkedPrefix) {
		t.Fatalf("walked waypoint update error = %v, want ErrWalkedPrefix", err)
	}
	if err := r.UpdateWaypoint("agent", 1, 9, "b"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("out of range update error = %v, want ErrInvalidRequest", err)
	}
	if err := r.UpdateWaypoint("agent", 1, 1, "b"); err != nil {
		t.Fatalf("unwalked waypoint update failed: %v", err)
	}
	if err := r.UpdateWaypoint("agent", 0, 1, "c"); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale waypoint update error = %v, want ErrStaleGeneration", err)
	}
}

func TestAdvanceRejectsWithoutPlan(t *testing.T) {
	r := newPatrolReplanner(4)
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	mustPublishPatrolRoute(t, r, "agent", "a", "c")
	if _, err := r.Advance("agent"); !errors.Is(err, impl.ErrPlanIncomplete) {
		t.Fatalf("advance without plan error = %v, want ErrPlanIncomplete", err)
	}
}

func TestAdvanceMovesAlongPublishedPath(t *testing.T) {
	r := newPatrolReplanner(8)
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	mustPublishPatrolRoute(t, r, "agent", "a", "c")
	mustReplanReady(t, r, "agent")
	mustPublishPatrolPlan(t, r, "agent", 1)
	first, err := r.Advance("agent")
	if err != nil {
		t.Fatalf("first Advance failed: %v", err)
	}
	if first.CurrentNode != "b" || first.WaypointIndex != 1 || first.Complete {
		t.Fatalf("progress after first advance = %+v, want at b still targeting waypoint 1", first)
	}
	second, err := r.Advance("agent")
	if err != nil {
		t.Fatalf("second Advance failed: %v", err)
	}
	if second.CurrentNode != "c" || second.WaypointIndex != 2 || !second.Complete {
		t.Fatalf("progress after second advance = %+v, want route complete at c", second)
	}
	if !reflect.DeepEqual(second.Visited, []string{"a", "c"}) {
		t.Fatalf("visited prefix = %v, want [a c]", second.Visited)
	}
	if _, err := r.Advance("agent"); !errors.Is(err, impl.ErrRouteComplete) {
		t.Fatalf("advance after completion error = %v, want ErrRouteComplete", err)
	}
}

func TestLingerSideStepsThenAbandons(t *testing.T) {
	r := impl.NewPatrolRouteReplanner(impl.PatrolConfig{
		ExpandBudget: 4,
		LingerFrames: 0,
		MaxSideSteps: 1,
		MaxAbandons:  2,
	})
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	mustPublishPatrolRoute(t, r, "agent", "a", "c")
	first, err := r.Linger("agent")
	if err != nil {
		t.Fatalf("first Linger failed: %v", err)
	}
	if first.Status != "side_step" || first.SideSteps != 1 || first.Waypoint != "c" {
		t.Fatalf("first linger = %+v, want one side step at c", first)
	}
	second, err := r.Linger("agent")
	if err != nil {
		t.Fatalf("second Linger failed: %v", err)
	}
	if second.Status != "abandoned" || second.Abandoned != 1 {
		t.Fatalf("second linger = %+v, want the waypoint abandoned once", second)
	}
	if progress := mustProgress(t, r, "agent"); progress.WaypointIndex != 2 {
		t.Fatalf("waypoint index after abandonment = %d, want 2", progress.WaypointIndex)
	}
	if stats := r.Stats(); stats.SideSteps != 1 || stats.AbandonedWaypoints != 1 || stats.SkippedWaypoints != 1 {
		t.Fatalf("stats after abandonment = %+v, want one side step and one skipped waypoint", stats)
	}
}

func TestLingerAbandonBudgetRejects(t *testing.T) {
	r := impl.NewPatrolRouteReplanner(impl.PatrolConfig{
		ExpandBudget: 4,
		LingerFrames: 0,
		MaxSideSteps: 0,
		MaxAbandons:  0,
	})
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	mustPublishPatrolRoute(t, r, "agent", "a", "c")
	if _, err := r.Linger("agent"); !errors.Is(err, impl.ErrAbandonBudget) {
		t.Fatalf("abandon without budget error = %v, want ErrAbandonBudget", err)
	}
	if progress := mustProgress(t, r, "agent"); progress.WaypointIndex != 1 {
		t.Fatalf("waypoint index after refused abandonment = %d, want 1", progress.WaypointIndex)
	}
	if stats := r.Stats(); stats.SkippedWaypoints != 0 {
		t.Fatalf("skipped waypoints = %d, want 0", stats.SkippedWaypoints)
	}
}

func TestSnapshotRestorePreservesProgress(t *testing.T) {
	r := newPatrolReplanner(8)
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	mustPublishPatrolRoute(t, r, "agent", "a", "c")
	mustReplanReady(t, r, "agent")
	mustPublishPatrolPlan(t, r, "agent", 1)
	if _, err := r.Advance("agent"); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	before := mustProgress(t, r, "agent")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPatrolReplanner(8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := mustProgress(t, restored, "agent")
	if after.Generation != before.Generation || after.CurrentNode != before.CurrentNode ||
		after.WaypointIndex != before.WaypointIndex || after.Complete != before.Complete {
		t.Fatalf("restored progress = %+v, want %+v", after, before)
	}
	if !reflect.DeepEqual(after.Visited, before.Visited) || !reflect.DeepEqual(after.Path, before.Path) {
		t.Fatalf("restored prefix/path = %v/%v, want %v/%v", after.Visited, after.Path, before.Visited, before.Path)
	}
	if stats := restored.Stats(); stats.Generations != 2 || stats.Agents != 1 {
		t.Fatalf("restored stats = %+v, want one agent at generation 2", stats)
	}
	next, err := restored.Advance("agent")
	if err != nil {
		t.Fatalf("Advance after restore failed: %v", err)
	}
	if next.CurrentNode != "c" || !next.Complete {
		t.Fatalf("progress after restored advance = %+v, want complete at c", next)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	r := newPatrolReplanner(4)
	mustAddPatrolEdge(t, r, "a", "b")
	mustAddPatrolEdge(t, r, "b", "c")
	mustPublishPatrolRoute(t, r, "agent", "a", "c")
	if err := r.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	progress := mustProgress(t, r, "agent")
	if progress.Generation != 1 || progress.CurrentNode != "a" {
		t.Fatalf("progress after bad restore = %+v, want generation 1 at a", progress)
	}
	if err := r.SetEdgeVisible("a", "b", false); err != nil {
		t.Fatalf("edge visibility after bad restore failed: %v", err)
	}
}
