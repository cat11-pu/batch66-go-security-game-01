package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch66-go-game-render-01"
)

func newRefiner(maxDepth, faceBudget int) *impl.SubdivisionSurfaceRefiner {
	return impl.NewSubdivisionSurfaceRefiner(impl.RefinerConfig{MaxDepth: maxDepth, FaceBudget: faceBudget})
}

func quadMesh(id string) impl.MeshDescriptor {
	return impl.MeshDescriptor{
		ID: id,
		Vertices: []impl.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 1, Y: 0, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: 0, Y: 1, Z: 0},
		},
		Faces: []impl.Face{{Verts: []int{0, 1, 2, 3}}},
	}
}

func cubeMesh(id string) impl.MeshDescriptor {
	return impl.MeshDescriptor{
		ID: id,
		Vertices: []impl.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 1, Y: 0, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: 0, Y: 1, Z: 0},
			{X: 0, Y: 0, Z: 1},
			{X: 1, Y: 0, Z: 1},
			{X: 1, Y: 1, Z: 1},
			{X: 0, Y: 1, Z: 1},
		},
		Faces: []impl.Face{
			{Verts: []int{0, 3, 2, 1}},
			{Verts: []int{4, 5, 6, 7}},
			{Verts: []int{0, 1, 5, 4}},
			{Verts: []int{3, 7, 6, 2}},
			{Verts: []int{0, 4, 7, 3}},
			{Verts: []int{1, 2, 6, 5}},
		},
	}
}

func mustRegister(t *testing.T, r *impl.SubdivisionSurfaceRefiner, m impl.MeshDescriptor) int {
	t.Helper()
	revision, err := r.RegisterMesh(m)
	if err != nil {
		t.Fatalf("RegisterMesh(%q) failed: %v", m.ID, err)
	}
	return revision
}

func mustAdvance(t *testing.T, r *impl.SubdivisionSurfaceRefiner, meshID string) impl.SubdivisionResult {
	t.Helper()
	result, err := r.Advance(meshID)
	if err != nil {
		t.Fatalf("Advance(%q) failed: %v", meshID, err)
	}
	return result
}

func TestRegisterMeshValidatesTopology(t *testing.T) {
	r := newRefiner(2, 1000)
	if _, err := r.RegisterMesh(impl.MeshDescriptor{ID: " "}); !errors.Is(err, impl.ErrInvalidMesh) {
		t.Fatalf("blank mesh id error = %v, want ErrInvalidMesh", err)
	}
	if _, err := r.RegisterMesh(impl.MeshDescriptor{ID: "no-faces"}); !errors.Is(err, impl.ErrInvalidMesh) {
		t.Fatalf("mesh without faces error = %v, want ErrInvalidMesh", err)
	}
	broken := quadMesh("bad-index")
	broken.Faces[0].Verts[2] = 9
	if _, err := r.RegisterMesh(broken); !errors.Is(err, impl.ErrInvalidMesh) {
		t.Fatalf("out of range index error = %v, want ErrInvalidMesh", err)
	}
	short := impl.MeshDescriptor{
		ID:       "short-face",
		Vertices: quadMesh("short-face").Vertices,
		Faces:    []impl.Face{{Verts: []int{0, 1}}},
	}
	if _, err := r.RegisterMesh(short); !errors.Is(err, impl.ErrInvalidMesh) {
		t.Fatalf("two vertex face error = %v, want ErrInvalidMesh", err)
	}
	if stats := r.Stats(); stats.Meshes != 0 {
		t.Fatalf("stats after rejected meshes = %+v, want no registered mesh", stats)
	}
}

func TestRegisterMeshRejectsDuplicateIDs(t *testing.T) {
	r := newRefiner(2, 1000)
	mustRegister(t, r, quadMesh("mesh-a"))
	if _, err := r.RegisterMesh(quadMesh("mesh-a")); !errors.Is(err, impl.ErrMeshExists) {
		t.Fatalf("duplicate mesh error = %v, want ErrMeshExists", err)
	}
	if stats := r.Stats(); stats.Meshes != 1 {
		t.Fatalf("stats = %+v, want one mesh", stats)
	}
}

func TestSetDepthEnforcesHardCap(t *testing.T) {
	r := newRefiner(2, 1000)
	mustRegister(t, r, quadMesh("mesh-a"))
	if err := r.SetDepth("mesh-a", 3); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("depth above cap error = %v, want ErrDepthLimit", err)
	}
	if err := r.SetDepth("mesh-a", 0); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("zero depth error = %v, want ErrDepthLimit", err)
	}
	if err := r.SetDepth("mesh-ghost", 1); !errors.Is(err, impl.ErrMeshNotFound) {
		t.Fatalf("unknown mesh depth error = %v, want ErrMeshNotFound", err)
	}
	if err := r.SetDepth("mesh-a", 2); err != nil {
		t.Fatalf("valid depth failed: %v", err)
	}
	if depth, err := r.Depth("mesh-a"); err != nil || depth != 2 {
		t.Fatalf("Depth = %d/%v, want 2", depth, err)
	}
}

func TestSetCreaseRequiresKnownEdge(t *testing.T) {
	r := newRefiner(2, 1000)
	mustRegister(t, r, cubeMesh("cube"))
	if err := r.SetCrease("cube", impl.EdgeKey{A: 0, B: 1}, true); err != nil {
		t.Fatalf("marking an existing edge failed: %v", err)
	}
	if err := r.SetCrease("cube", impl.EdgeKey{A: 0, B: 7}, true); !errors.Is(err, impl.ErrEdgeNotFound) {
		t.Fatalf("diagonal mark error = %v, want ErrEdgeNotFound", err)
	}
	if err := r.SetCrease("mesh-ghost", impl.EdgeKey{A: 0, B: 1}, true); !errors.Is(err, impl.ErrMeshNotFound) {
		t.Fatalf("unknown mesh crease error = %v, want ErrMeshNotFound", err)
	}
	if err := r.SetCrease("cube", impl.EdgeKey{A: 0, B: 1}, false); err != nil {
		t.Fatalf("clearing a crease failed: %v", err)
	}
	if stats := r.Stats(); stats.Creases != 0 {
		t.Fatalf("crease count after clear = %d, want 0", stats.Creases)
	}
}

func TestQuadSubdivisionCountsAndOrdering(t *testing.T) {
	r := newRefiner(1, 1000)
	mustRegister(t, r, quadMesh("quad"))
	result := mustAdvance(t, r, "quad")
	if result.Level != 1 || result.Faces != 4 || result.Vertices != 9 {
		t.Fatalf("result = %+v, want level 1 with 4 faces and 9 vertices", result)
	}
	faces, err := r.Faces("quad")
	if err != nil {
		t.Fatalf("Faces failed: %v", err)
	}
	first := faces[0].Verts
	want := []int{0, 1, 6, 3}
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("first quad vertices = %v, want %v", first, want)
	}
	vertices, err := r.Vertices("quad")
	if err != nil || len(vertices) != 9 {
		t.Fatalf("Vertices length = %d/%v, want 9", len(vertices), err)
	}
	if vertices[5].X != 0 || vertices[6].X != 1 {
		t.Fatalf("original vertices were not renumbered first: %+v", vertices[5:7])
	}
}

func TestCubeSubdivisionCounts(t *testing.T) {
	r := newRefiner(1, 1000)
	mustRegister(t, r, cubeMesh("cube"))
	result := mustAdvance(t, r, "cube")
	if result.Faces != 24 || result.Vertices != 26 {
		t.Fatalf("result = %+v, want 24 faces and 26 vertices", result)
	}
	faces, err := r.Faces("cube")
	if err != nil || len(faces) != 24 {
		t.Fatalf("Faces length = %d/%v, want 24", len(faces), err)
	}
	for i, face := range faces {
		if len(face.Verts) != 4 {
			t.Fatalf("face %d has %d vertices, want 4", i, len(face.Verts))
		}
		for _, index := range face.Verts {
			if index < 0 || index >= 26 {
				t.Fatalf("face %d references vertex %d outside 0..25", i, index)
			}
		}
	}
}

func TestAdvanceRejectsFaceBudgetWithoutCommit(t *testing.T) {
	r := newRefiner(1, 3)
	mustRegister(t, r, quadMesh("quad"))
	if _, err := r.Advance("quad"); !errors.Is(err, impl.ErrFaceBudget) {
		t.Fatalf("over budget advance error = %v, want ErrFaceBudget", err)
	}
	if cursor, err := r.Cursor("quad"); err != nil || cursor != 0 {
		t.Fatalf("cursor = %d/%v, want 0 after rejected level", cursor, err)
	}
	if faces, err := r.Faces("quad"); err != nil || len(faces) != 1 {
		t.Fatalf("faces = %d/%v, want the original single face", len(faces), err)
	}
	exact := newRefiner(1, 4)
	mustRegister(t, exact, quadMesh("quad"))
	if result := mustAdvance(t, exact, "quad"); result.Faces != 4 {
		t.Fatalf("exact budget result = %+v, want 4 faces", result)
	}
}

func TestAdvanceStopsAtDepthCursor(t *testing.T) {
	r := newRefiner(2, 1000)
	mustRegister(t, r, quadMesh("quad"))
	if err := r.SetDepth("quad", 2); err != nil {
		t.Fatalf("SetDepth failed: %v", err)
	}
	first := mustAdvance(t, r, "quad")
	if first.Level != 1 || first.Faces != 4 {
		t.Fatalf("first level = %+v, want level 1 with 4 faces", first)
	}
	second := mustAdvance(t, r, "quad")
	if second.Level != 2 || second.Faces != 16 {
		t.Fatalf("second level = %+v, want level 2 with 16 faces", second)
	}
	if _, err := r.Advance("quad"); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("advance past depth error = %v, want ErrDepthLimit", err)
	}
	if cursor, err := r.Cursor("quad"); err != nil || cursor != 2 {
		t.Fatalf("cursor = %d/%v, want 2", cursor, err)
	}
}

func TestResetReturnsToOriginalMesh(t *testing.T) {
	r := newRefiner(2, 1000)
	mustRegister(t, r, quadMesh("quad"))
	if err := r.SetCrease("quad", impl.EdgeKey{A: 0, B: 1}, true); err != nil {
		t.Fatalf("SetCrease failed: %v", err)
	}
	mustAdvance(t, r, "quad")
	if err := r.Reset("quad"); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if cursor, err := r.Cursor("quad"); err != nil || cursor != 0 {
		t.Fatalf("cursor after reset = %d/%v, want 0", cursor, err)
	}
	faces, err := r.Faces("quad")
	if err != nil || len(faces) != 1 || len(faces[0].Verts) != 4 {
		t.Fatalf("faces after reset = %v/%v, want the original quad", faces, err)
	}
	vertices, err := r.Vertices("quad")
	if err != nil || len(vertices) != 4 {
		t.Fatalf("vertices after reset = %d/%v, want 4", len(vertices), err)
	}
	if creases, err := r.CreaseEdges("quad"); err != nil || len(creases) != 1 {
		t.Fatalf("crease edges after reset = %v/%v, want one mark", creases, err)
	}
}

func TestDeterministicVertexOrderingAcrossIDs(t *testing.T) {
	left := newRefiner(1, 1000)
	right := newRefiner(1, 1000)
	mustRegister(t, left, cubeMesh("cube-left"))
	mustRegister(t, right, cubeMesh("cube-right"))
	mustAdvance(t, left, "cube-left")
	mustAdvance(t, right, "cube-right")
	leftVertices, err := left.Vertices("cube-left")
	if err != nil {
		t.Fatalf("left Vertices failed: %v", err)
	}
	rightVertices, err := right.Vertices("cube-right")
	if err != nil {
		t.Fatalf("right Vertices failed: %v", err)
	}
	if !reflect.DeepEqual(leftVertices, rightVertices) {
		t.Fatalf("vertex order depends on the mesh id")
	}
	leftFaces, err := left.Faces("cube-left")
	if err != nil {
		t.Fatalf("left Faces failed: %v", err)
	}
	rightFaces, err := right.Faces("cube-right")
	if err != nil {
		t.Fatalf("right Faces failed: %v", err)
	}
	if !reflect.DeepEqual(leftFaces, rightFaces) {
		t.Fatalf("face order depends on the mesh id")
	}
}

func TestSnapshotRestoreContinuesFromCursor(t *testing.T) {
	r := newRefiner(3, 1000)
	mustRegister(t, r, cubeMesh("cube"))
	if err := r.SetDepth("cube", 2); err != nil {
		t.Fatalf("SetDepth failed: %v", err)
	}
	mustAdvance(t, r, "cube")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRefiner(3, 1000)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if cursor, err := restored.Cursor("cube"); err != nil || cursor != 1 {
		t.Fatalf("restored cursor = %d/%v, want 1", cursor, err)
	}
	second := mustAdvance(t, restored, "cube")
	if second.Level != 2 || second.Faces != 96 || second.Vertices != 98 {
		t.Fatalf("second level = %+v, want level 2 with 96 faces and 98 vertices", second)
	}
	if stats := restored.Stats(); stats.Advances != 2 {
		t.Fatalf("restored stats = %+v, want two committed advances", stats)
	}
}

func TestRestoreRejectsMalformedPayloadAndKeepsState(t *testing.T) {
	r := newRefiner(2, 1000)
	mustRegister(t, r, quadMesh("quad"))
	mustAdvance(t, r, "quad")
	before := r.Stats()
	if err := r.Restore([]byte("not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := r.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if cursor, err := r.Cursor("quad"); err != nil || cursor != 1 {
		t.Fatalf("cursor after bad restore = %d/%v, want 1", cursor, err)
	}
}

func TestStatsCountsMeshesAdvancesAndCreases(t *testing.T) {
	r := newRefiner(2, 1000)
	mustRegister(t, r, quadMesh("quad-a"))
	mustRegister(t, r, quadMesh("quad-b"))
	if err := r.SetCrease("quad-a", impl.EdgeKey{A: 3, B: 2}, true); err != nil {
		t.Fatalf("SetCrease failed: %v", err)
	}
	mustAdvance(t, r, "quad-a")
	stats := r.Stats()
	if stats.Meshes != 2 || stats.Creases != 1 || stats.Advances != 1 {
		t.Fatalf("stats = %+v, want two meshes, one crease and one advance", stats)
	}
	if stats.Vertices != 13 || stats.Faces != 5 {
		t.Fatalf("totals = %d vertices/%d faces, want 13/5", stats.Vertices, stats.Faces)
	}
}

func TestCreaseEdgesListedInAscendingOrder(t *testing.T) {
	r := newRefiner(2, 1000)
	mustRegister(t, r, cubeMesh("cube"))
	if err := r.SetCrease("cube", impl.EdgeKey{A: 5, B: 6}, true); err != nil {
		t.Fatalf("first crease failed: %v", err)
	}
	if err := r.SetCrease("cube", impl.EdgeKey{A: 1, B: 0}, true); err != nil {
		t.Fatalf("second crease failed: %v", err)
	}
	creases, err := r.CreaseEdges("cube")
	if err != nil {
		t.Fatalf("CreaseEdges failed: %v", err)
	}
	want := []impl.EdgeKey{{A: 0, B: 1}, {A: 5, B: 6}}
	if !reflect.DeepEqual(creases, want) {
		t.Fatalf("crease edges = %v, want %v", creases, want)
	}
}

func TestConcurrentAdvanceCommitsOnce(t *testing.T) {
	r := newRefiner(1, 1000)
	mustRegister(t, r, quadMesh("quad"))
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.Advance("quad")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	successes := 0
	depthHits := 0
	for err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrDepthLimit):
			depthHits++
		default:
			t.Fatalf("concurrent advance error = %v", err)
		}
	}
	if successes != 1 || depthHits != workers-1 {
		t.Fatalf("successes = %d, depth hits = %d, want 1 and %d", successes, depthHits, workers-1)
	}
	if cursor, err := r.Cursor("quad"); err != nil || cursor != 1 {
		t.Fatalf("cursor = %d/%v, want 1", cursor, err)
	}
	if faces, err := r.Faces("quad"); err != nil || len(faces) != 4 {
		t.Fatalf("faces = %d/%v, want 4", len(faces), err)
	}
}
