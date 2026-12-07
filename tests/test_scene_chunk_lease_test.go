package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-dev-08"
)

func newSceneLease(bytes, chunks int) *impl.SceneChunkLease {
	return impl.NewSceneChunkLease(impl.SceneConfig{
		FrameByteBudget:  bytes,
		FrameChunkBudget: chunks,
	})
}

func mustRegisterChunk(t *testing.T, s *impl.SceneChunkLease, chunkID string, size int) {
	t.Helper()
	if err := s.RegisterChunk(chunkID, size); err != nil {
		t.Fatalf("RegisterChunk(%q, %d) failed: %v", chunkID, size, err)
	}
}

func mustRequestChunkLoad(t *testing.T, s *impl.SceneChunkLease, chunkID string, priority int, seq int64) {
	t.Helper()
	if err := s.RequestLoad(chunkID, priority, seq); err != nil {
		t.Fatalf("RequestLoad(%q, %d, %d) failed: %v", chunkID, priority, seq, err)
	}
}

func mustLoadSceneFrame(t *testing.T, s *impl.SceneChunkLease) impl.FrameLoadResult {
	t.Helper()
	result, err := s.LoadFrame()
	if err != nil {
		t.Fatalf("LoadFrame failed: %v", err)
	}
	return result
}

func mustAcquireSceneLease(t *testing.T, s *impl.SceneChunkLease, chunkID, holder string) impl.LeaseTicket {
	t.Helper()
	ticket, err := s.AcquireLease(chunkID, holder)
	if err != nil {
		t.Fatalf("AcquireLease(%q, %q) failed: %v", chunkID, holder, err)
	}
	return ticket
}

func TestRegisterChunkValidatesAndRejectsDuplicates(t *testing.T) {
	s := newSceneLease(100, 5)
	cfg := s.Config()
	if cfg.FrameByteBudget != 100 || cfg.FrameChunkBudget != 5 {
		t.Fatalf("Config = %+v, want the budgets passed in", cfg)
	}
	if err := s.RegisterChunk("", 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank chunk error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RegisterChunk("chunk-a", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero size error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterChunk(t, s, "chunk-a", 100)
	if err := s.RegisterChunk("chunk-a", 50); !errors.Is(err, impl.ErrChunkExists) {
		t.Fatalf("duplicate chunk error = %v, want ErrChunkExists", err)
	}
	if _, ok := s.Chunk("chunk-ghost"); ok {
		t.Fatal("Chunk reported an unregistered chunk")
	}
	info, ok := s.Chunk("chunk-a")
	if !ok || info.State != impl.ChunkNotResident || info.Generation != 0 || info.Leases != 0 {
		t.Fatalf("Chunk = %+v/%v, want a non-resident generation 0 chunk", info, ok)
	}
}

func TestRequestLoadValidatesInputAndDuplicates(t *testing.T) {
	s := newSceneLease(100, 5)
	mustRegisterChunk(t, s, "chunk-a", 10)
	mustRegisterChunk(t, s, "chunk-b", 10)
	if err := s.RequestLoad("", 1, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank chunk error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RequestLoad("chunk-a", -1, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative priority error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RequestLoad("chunk-a", 1, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero request sequence error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RequestLoad("chunk-ghost", 1, 1); !errors.Is(err, impl.ErrChunkNotFound) {
		t.Fatalf("unknown chunk error = %v, want ErrChunkNotFound", err)
	}
	mustRequestChunkLoad(t, s, "chunk-a", 1, 1)
	if err := s.RequestLoad("chunk-a", 2, 2); !errors.Is(err, impl.ErrRequestPending) {
		t.Fatalf("second request for the same chunk error = %v, want ErrRequestPending", err)
	}
	if err := s.RequestLoad("chunk-b", 1, 1); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("reused request sequence error = %v, want ErrDuplicateRequest", err)
	}
	if stats := s.Stats(); stats.PendingLoads != 1 || stats.AdmittedTotal != 0 {
		t.Fatalf("Stats = %+v, want one pending request and no admissions", stats)
	}
}

func TestRequestLoadRejectsResidentAndUnloadPending(t *testing.T) {
	s := newSceneLease(1000, 5)
	mustRegisterChunk(t, s, "chunk-a", 10)
	mustRegisterChunk(t, s, "chunk-b", 10)
	mustRequestChunkLoad(t, s, "chunk-a", 1, 1)
	mustRequestChunkLoad(t, s, "chunk-b", 1, 2)
	if result := mustLoadSceneFrame(t, s); len(result.Admitted) != 2 {
		t.Fatalf("admitted chunks = %d, want 2", len(result.Admitted))
	}
	if err := s.RequestLoad("chunk-a", 1, 3); !errors.Is(err, impl.ErrChunkResident) {
		t.Fatalf("resident load error = %v, want ErrChunkResident", err)
	}
	ticket := mustAcquireSceneLease(t, s, "chunk-b", "physics")
	if ticket.Generation != 1 {
		t.Fatalf("ticket generation = %d, want 1", ticket.Generation)
	}
	if _, err := s.RequestUnload("chunk-b"); err != nil {
		t.Fatalf("RequestUnload failed: %v", err)
	}
	if err := s.RequestLoad("chunk-b", 1, 4); !errors.Is(err, impl.ErrUnloadPending) {
		t.Fatalf("load during unload error = %v, want ErrUnloadPending", err)
	}
}

func TestSetFrameRejectsRegression(t *testing.T) {
	s := newSceneLease(100, 5)
	if err := s.SetFrame(-1); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("negative frame error = %v, want ErrInvalidFrame", err)
	}
	if err := s.SetFrame(3); err != nil {
		t.Fatalf("SetFrame(3) failed: %v", err)
	}
	if frame := s.Frame(); frame != 3 {
		t.Fatalf("Frame = %d, want 3", frame)
	}
	if err := s.SetFrame(3); err != nil {
		t.Fatalf("same frame failed: %v", err)
	}
	if err := s.SetFrame(2); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("regressed frame error = %v, want ErrFrameRegression", err)
	}
	if frame := s.Frame(); frame != 3 {
		t.Fatalf("Frame after failed regression = %d, want 3", frame)
	}
}

func TestLoadFrameAdmitsByPriority(t *testing.T) {
	s := newSceneLease(1000, 5)
	mustRegisterChunk(t, s, "chunk-a", 10)
	mustRegisterChunk(t, s, "chunk-b", 10)
	mustRegisterChunk(t, s, "chunk-c", 10)
	mustRequestChunkLoad(t, s, "chunk-c", 1, 1)
	mustRequestChunkLoad(t, s, "chunk-a", 5, 2)
	mustRequestChunkLoad(t, s, "chunk-b", 5, 3)
	result := mustLoadSceneFrame(t, s)
	if result.Frame != 0 {
		t.Fatalf("result frame = %d, want 0", result.Frame)
	}
	if result.BytesUsed != 30 || len(result.Skipped) != 0 {
		t.Fatalf("result = %+v, want 30 bytes and no skipped requests", result)
	}
	if len(result.Admitted) != 3 {
		t.Fatalf("admitted chunks = %d, want 3", len(result.Admitted))
	}
	want := []string{"chunk-a", "chunk-b", "chunk-c"}
	for i, admission := range result.Admitted {
		if admission.ChunkID != want[i] || admission.Generation != 1 {
			t.Fatalf("admission %d = %+v, want %q at generation 1", i, admission, want[i])
		}
	}
	info, ok := s.Chunk("chunk-a")
	if !ok || info.State != impl.ChunkResidentState || info.Generation != 1 {
		t.Fatalf("Chunk(chunk-a) = %+v/%v, want resident at generation 1", info, ok)
	}
}

func TestLoadFrameSkipsChunkOverByteBudget(t *testing.T) {
	s := newSceneLease(100, 5)
	mustRegisterChunk(t, s, "chunk-a", 60)
	mustRegisterChunk(t, s, "chunk-b", 50)
	mustRequestChunkLoad(t, s, "chunk-a", 10, 1)
	mustRequestChunkLoad(t, s, "chunk-b", 5, 2)
	result := mustLoadSceneFrame(t, s)
	if result.BytesUsed != 60 || len(result.Admitted) != 1 || result.Admitted[0].ChunkID != "chunk-a" {
		t.Fatalf("first frame = %+v, want only chunk-a with 60 bytes", result)
	}
	if len(result.Skipped) != 1 || result.Skipped[0].ChunkID != "chunk-b" {
		t.Fatalf("skipped requests = %+v, want chunk-b", result.Skipped)
	}
	if info, _ := s.Chunk("chunk-b"); info.State != impl.ChunkNotResident {
		t.Fatalf("chunk-b state = %q, want not resident", info.State)
	}
	if err := s.SetFrame(1); err != nil {
		t.Fatalf("SetFrame(1) failed: %v", err)
	}
	second := mustLoadSceneFrame(t, s)
	if second.BytesUsed != 50 || len(second.Admitted) != 1 || second.Admitted[0].ChunkID != "chunk-b" {
		t.Fatalf("second frame = %+v, want chunk-b with 50 bytes", second)
	}
	if len(second.Skipped) != 0 {
		t.Fatalf("second frame skipped = %+v, want none", second.Skipped)
	}
	if info, _ := s.Chunk("chunk-b"); info.Generation != 1 || info.State != impl.ChunkResidentState {
		t.Fatalf("chunk-b after admission = %+v, want resident at generation 1", info)
	}
}

func TestLoadFrameSkipsOverChunkBudget(t *testing.T) {
	s := newSceneLease(1000, 1)
	mustRegisterChunk(t, s, "chunk-a", 10)
	mustRegisterChunk(t, s, "chunk-b", 10)
	mustRequestChunkLoad(t, s, "chunk-a", 5, 1)
	mustRequestChunkLoad(t, s, "chunk-b", 1, 2)
	first := mustLoadSceneFrame(t, s)
	if len(first.Admitted) != 1 || first.Admitted[0].ChunkID != "chunk-a" || len(first.Skipped) != 1 {
		t.Fatalf("first frame = %+v, want only chunk-a admitted", first)
	}
	if err := s.SetFrame(1); err != nil {
		t.Fatalf("SetFrame(1) failed: %v", err)
	}
	second := mustLoadSceneFrame(t, s)
	if len(second.Admitted) != 1 || second.Admitted[0].ChunkID != "chunk-b" || second.BytesUsed != 10 {
		t.Fatalf("second frame = %+v, want chunk-b admitted", second)
	}
	if stats := s.Stats(); stats.AdmittedTotal != 2 {
		t.Fatalf("admitted total = %d, want 2", stats.AdmittedTotal)
	}
}

func TestAcquireLeaseRequiresResidentChunk(t *testing.T) {
	s := newSceneLease(100, 5)
	mustRegisterChunk(t, s, "chunk-a", 10)
	if _, err := s.AcquireLease("chunk-a", "physics"); !errors.Is(err, impl.ErrChunkNotResident) {
		t.Fatalf("non-resident lease error = %v, want ErrChunkNotResident", err)
	}
	if _, err := s.AcquireLease("chunk-ghost", "physics"); !errors.Is(err, impl.ErrChunkNotFound) {
		t.Fatalf("unknown chunk lease error = %v, want ErrChunkNotFound", err)
	}
	mustRequestChunkLoad(t, s, "chunk-a", 1, 1)
	mustLoadSceneFrame(t, s)
	if _, err := s.AcquireLease("chunk-a", ""); !errors.Is(err, impl.ErrInvalidHolder) {
		t.Fatalf("blank holder error = %v, want ErrInvalidHolder", err)
	}
	if _, err := s.AcquireLease("chunk-a", "camera"); !errors.Is(err, impl.ErrInvalidHolder) {
		t.Fatalf("unknown holder error = %v, want ErrInvalidHolder", err)
	}
	ticket := mustAcquireSceneLease(t, s, "chunk-a", "physics")
	if ticket.ChunkID != "chunk-a" || ticket.Holder != "physics" || ticket.Generation != 1 {
		t.Fatalf("ticket = %+v, want chunk-a/physics at generation 1", ticket)
	}
}

func TestAcquireLeaseAssignsIncreasingTickets(t *testing.T) {
	s := newSceneLease(100, 5)
	mustRegisterChunk(t, s, "chunk-a", 10)
	mustRequestChunkLoad(t, s, "chunk-a", 1, 1)
	mustLoadSceneFrame(t, s)
	first := mustAcquireSceneLease(t, s, "chunk-a", "physics")
	second := mustAcquireSceneLease(t, s, "chunk-a", "render")
	if first.TicketID == second.TicketID {
		t.Fatalf("ticket ids = %d/%d, want different ids", first.TicketID, second.TicketID)
	}
	if second.TicketID <= first.TicketID {
		t.Fatalf("ticket ids = %d/%d, want increasing ids", first.TicketID, second.TicketID)
	}
	if count := s.LeaseCount("chunk-a"); count != 2 {
		t.Fatalf("LeaseCount = %d, want 2", count)
	}
	info, _ := s.Chunk("chunk-a")
	if info.Leases != 2 {
		t.Fatalf("chunk leases = %d, want 2", info.Leases)
	}
	if stats := s.Stats(); stats.ActiveLeases != 2 {
		t.Fatalf("active leases = %d, want 2", stats.ActiveLeases)
	}
	if err := s.ReleaseLease(first); err != nil {
		t.Fatalf("ReleaseLease failed: %v", err)
	}
	if count := s.LeaseCount("chunk-a"); count != 1 {
		t.Fatalf("LeaseCount after release = %d, want 1", count)
	}
	if err := s.ReleaseLease(first); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("second release error = %v, want ErrLeaseExpired", err)
	}
	if err := s.ReleaseLease(impl.LeaseTicket{TicketID: 999, ChunkID: "chunk-a", Holder: "physics", Generation: 1}); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("unknown ticket error = %v, want ErrLeaseExpired", err)
	}
	if count := s.LeaseCount("chunk-a"); count != 1 {
		t.Fatalf("LeaseCount after rejected releases = %d, want 1", count)
	}
}

func TestRequestUnloadCompletesWhenNoLeases(t *testing.T) {
	s := newSceneLease(100, 5)
	mustRegisterChunk(t, s, "chunk-a", 10)
	mustRequestChunkLoad(t, s, "chunk-a", 1, 1)
	mustLoadSceneFrame(t, s)
	ticket := mustAcquireSceneLease(t, s, "chunk-a", "physics")
	if err := s.ReleaseLease(ticket); err != nil {
		t.Fatalf("ReleaseLease failed: %v", err)
	}
	unload, err := s.RequestUnload("chunk-a")
	if err != nil {
		t.Fatalf("RequestUnload failed: %v", err)
	}
	if !unload.Completed || unload.Generation != 1 {
		t.Fatalf("unload ticket = %+v, want completed at generation 1", unload)
	}
	info, ok := s.Chunk("chunk-a")
	if !ok || info.State != impl.ChunkNotResident || info.Generation != 2 || info.Leases != 0 {
		t.Fatalf("chunk after unload = %+v/%v, want non-resident at generation 2", info, ok)
	}
	if _, err := s.AcquireLease("chunk-a", "ai"); !errors.Is(err, impl.ErrChunkNotResident) {
		t.Fatalf("lease after unload error = %v, want ErrChunkNotResident", err)
	}
	if _, err := s.RequestUnload("chunk-a"); !errors.Is(err, impl.ErrChunkNotResident) {
		t.Fatalf("second unload error = %v, want ErrChunkNotResident", err)
	}
	mustRequestChunkLoad(t, s, "chunk-a", 1, 2)
	reloaded := mustLoadSceneFrame(t, s)
	if len(reloaded.Admitted) != 1 || reloaded.Admitted[0].Generation != 2 {
		t.Fatalf("reload admissions = %+v, want one admission at generation 2", reloaded.Admitted)
	}
	info, _ = s.Chunk("chunk-a")
	if info.State != impl.ChunkResidentState || info.Generation != 2 {
		t.Fatalf("chunk after reload = %+v, want resident at generation 2", info)
	}
}

func TestUnloadPendingRefusesNewLeases(t *testing.T) {
	s := newSceneLease(100, 5)
	mustRegisterChunk(t, s, "chunk-a", 10)
	mustRequestChunkLoad(t, s, "chunk-a", 1, 1)
	mustLoadSceneFrame(t, s)
	physics := mustAcquireSceneLease(t, s, "chunk-a", "physics")
	render := mustAcquireSceneLease(t, s, "chunk-a", "render")
	if render.Generation != 1 {
		t.Fatalf("second ticket generation = %d, want 1", render.Generation)
	}
	unload, err := s.RequestUnload("chunk-a")
	if err != nil {
		t.Fatalf("RequestUnload failed: %v", err)
	}
	if unload.Completed || unload.Generation != 1 {
		t.Fatalf("unload ticket = %+v, want pending at generation 1", unload)
	}
	info, _ := s.Chunk("chunk-a")
	if info.State != impl.ChunkUnloadPendingState || info.Generation != 1 {
		t.Fatalf("chunk after unload request = %+v, want pending at generation 1", info)
	}
	if _, err := s.AcquireLease("chunk-a", "ai"); !errors.Is(err, impl.ErrUnloadPending) {
		t.Fatalf("lease during unload error = %v, want ErrUnloadPending", err)
	}
	if err := s.ReleaseLease(physics); err != nil {
		t.Fatalf("release during unload failed: %v", err)
	}
	if count := s.LeaseCount("chunk-a"); count != 1 {
		t.Fatalf("LeaseCount after one release = %d, want 1", count)
	}
	info, _ = s.Chunk("chunk-a")
	if info.State != impl.ChunkUnloadPendingState || info.Generation != 1 {
		t.Fatalf("chunk after one release = %+v, want still pending", info)
	}
	if stats := s.Stats(); stats.UnloadPending != 1 || stats.ActiveLeases != 1 {
		t.Fatalf("Stats after pending unload = %+v, want one pending unload and one lease", stats)
	}
}

func TestRequestUnloadValidatesState(t *testing.T) {
	s := newSceneLease(100, 5)
	mustRegisterChunk(t, s, "chunk-a", 10)
	if _, err := s.RequestUnload("chunk-ghost"); !errors.Is(err, impl.ErrChunkNotFound) {
		t.Fatalf("unknown unload error = %v, want ErrChunkNotFound", err)
	}
	if _, err := s.RequestUnload("chunk-a"); !errors.Is(err, impl.ErrChunkNotResident) {
		t.Fatalf("non-resident unload error = %v, want ErrChunkNotResident", err)
	}
	mustRequestChunkLoad(t, s, "chunk-a", 1, 1)
	mustLoadSceneFrame(t, s)
	mustAcquireSceneLease(t, s, "chunk-a", "physics")
	if _, err := s.RequestUnload("chunk-a"); err != nil {
		t.Fatalf("first unload request failed: %v", err)
	}
	if _, err := s.RequestUnload("chunk-a"); !errors.Is(err, impl.ErrUnloadPending) {
		t.Fatalf("repeated unload error = %v, want ErrUnloadPending", err)
	}
}

func TestSnapshotRestorePreservesGenerationAndTickets(t *testing.T) {
	s := newSceneLease(100, 5)
	mustRegisterChunk(t, s, "chunk-a", 40)
	mustRegisterChunk(t, s, "chunk-b", 30)
	mustRequestChunkLoad(t, s, "chunk-a", 1, 1)
	mustLoadSceneFrame(t, s)
	ticket := mustAcquireSceneLease(t, s, "chunk-a", "physics")
	mustRequestChunkLoad(t, s, "chunk-b", 1, 2)
	if err := s.SetFrame(1); err != nil {
		t.Fatalf("SetFrame(1) failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSceneLease(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != s.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), s.Config())
	}
	if restored.Frame() != 1 {
		t.Fatalf("restored Frame = %d, want 1", restored.Frame())
	}
	info, ok := restored.Chunk("chunk-a")
	if !ok || info.State != impl.ChunkResidentState || info.Generation != 1 || info.Leases != 1 {
		t.Fatalf("restored chunk-a = %+v/%v, want resident at generation 1 with one lease", info, ok)
	}
	if err := restored.ReleaseLease(ticket); err != nil {
		t.Fatalf("release of restored ticket failed: %v", err)
	}
	if count := restored.LeaseCount("chunk-a"); count != 0 {
		t.Fatalf("LeaseCount after restored release = %d, want 0", count)
	}
	next := mustAcquireSceneLease(t, restored, "chunk-a", "render")
	if next.TicketID <= ticket.TicketID {
		t.Fatalf("ticket id after restore = %d, want greater than %d", next.TicketID, ticket.TicketID)
	}
	result := mustLoadSceneFrame(t, restored)
	if len(result.Admitted) != 1 || result.Admitted[0].ChunkID != "chunk-b" || result.Admitted[0].Generation != 1 {
		t.Fatalf("admissions after restore = %+v, want chunk-b at generation 1", result.Admitted)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	s := newSceneLease(100, 5)
	mustRegisterChunk(t, s, "chunk-a", 10)
	mustRequestChunkLoad(t, s, "chunk-a", 1, 1)
	mustLoadSceneFrame(t, s)
	ticket := mustAcquireSceneLease(t, s, "chunk-a", "physics")
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := s.Chunk("chunk-a")
	if !ok || info.State != impl.ChunkResidentState || info.Generation != 1 || info.Leases != 1 {
		t.Fatalf("chunk after failed restore = %+v/%v, want resident with one lease", info, ok)
	}
	if err := s.ReleaseLease(ticket); err != nil {
		t.Fatalf("release after failed restore failed: %v", err)
	}
	if count := s.LeaseCount("chunk-a"); count != 0 {
		t.Fatalf("LeaseCount after release = %d, want 0", count)
	}
}

func TestStatsCountsChunksLeasesAndPendingLoads(t *testing.T) {
	s := newSceneLease(100, 5)
	mustRegisterChunk(t, s, "chunk-a", 10)
	mustRegisterChunk(t, s, "chunk-b", 20)
	mustRegisterChunk(t, s, "chunk-c", 30)
	mustRequestChunkLoad(t, s, "chunk-a", 5, 1)
	mustRequestChunkLoad(t, s, "chunk-b", 3, 2)
	mustLoadSceneFrame(t, s)
	mustAcquireSceneLease(t, s, "chunk-a", "physics")
	mustRequestChunkLoad(t, s, "chunk-c", 1, 3)
	stats := s.Stats()
	if stats.Chunks != 3 || stats.Resident != 2 || stats.UnloadPending != 0 {
		t.Fatalf("chunk stats = %+v, want 3 chunks and 2 resident", stats)
	}
	if stats.ActiveLeases != 1 || stats.PendingLoads != 1 || stats.AdmittedTotal != 2 {
		t.Fatalf("lease stats = %+v, want 1 lease, 1 pending load and 2 admissions", stats)
	}
}
