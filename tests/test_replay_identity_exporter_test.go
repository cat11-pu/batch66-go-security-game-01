package task

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch66-go-game-dev-20"
)

func newIdentityExporter() *impl.ReplayIdentityExporter {
	return impl.NewReplayIdentityExporter(impl.ExportConfig{
		MaxMappingEntries: 4,
		MaxAliasLen:       4,
		MaxEvents:         4,
	})
}

func mustRegisterAlias(t *testing.T, e *impl.ReplayIdentityExporter, playerID, alias string) {
	t.Helper()
	if err := e.RegisterAlias(playerID, alias); err != nil {
		t.Fatalf("RegisterAlias(%q, %q) failed: %v", playerID, alias, err)
	}
}

func mustIngestReplay(t *testing.T, e *impl.ReplayIdentityExporter, replayID string, players []string, events []impl.ReplayEvent) {
	t.Helper()
	if err := e.IngestReplay(replayID, players, events); err != nil {
		t.Fatalf("IngestReplay(%q) failed: %v", replayID, err)
	}
}

func mustExportReplay(t *testing.T, e *impl.ReplayIdentityExporter, replayID, requestID string) impl.ExportResult {
	t.Helper()
	result, err := e.Export(replayID, requestID)
	if err != nil {
		t.Fatalf("Export(%q, %q) failed: %v", replayID, requestID, err)
	}
	return result
}

func chatEvent(actor, text string) impl.ReplayEvent {
	return impl.ReplayEvent{Kind: "chat", Actor: actor, Text: text}
}

func killEvent(actor, target string) impl.ReplayEvent {
	return impl.ReplayEvent{Kind: "kill", Actor: actor, Target: target}
}

func TestRegisterAliasValidates(t *testing.T) {
	e := newIdentityExporter()
	if err := e.RegisterAlias("", "A1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	if err := e.RegisterAlias("p1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank alias error = %v, want ErrInvalidRequest", err)
	}
	if err := e.RegisterAlias("p1", "abcdef"); !errors.Is(err, impl.ErrAliasTooLong) {
		t.Fatalf("long alias error = %v, want ErrAliasTooLong", err)
	}
	mustRegisterAlias(t, e, "p1", "A1")
	mustRegisterAlias(t, e, "p1", "B1")
	if stats := e.Stats(); stats.Aliases != 1 {
		t.Fatalf("aliases after re-registration = %d, want 1", stats.Aliases)
	}
}

func TestIngestReplayValidates(t *testing.T) {
	e := newIdentityExporter()
	if err := e.IngestReplay("", []string{"p1"}, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank replay error = %v, want ErrInvalidRequest", err)
	}
	if err := e.IngestReplay("replay-1", nil, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty players error = %v, want ErrInvalidRequest", err)
	}
	if err := e.IngestReplay("replay-1", []string{"p1", "p1"}, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate player error = %v, want ErrInvalidRequest", err)
	}
	if err := e.IngestReplay("replay-1", []string{"p1"}, []impl.ReplayEvent{{Kind: "trade", Actor: "p1"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown event kind error = %v, want ErrInvalidRequest", err)
	}
	mustIngestReplay(t, e, "replay-1", []string{"p1", "p2"}, []impl.ReplayEvent{chatEvent("p1", "hi")})
	if stats := e.Stats(); stats.Replays != 1 || stats.Players != 2 {
		t.Fatalf("stats after ingest = %+v, want one replay with two players", stats)
	}
}

func TestIngestReplayRejectsDuplicates(t *testing.T) {
	e := newIdentityExporter()
	mustIngestReplay(t, e, "replay-1", []string{"p1"}, []impl.ReplayEvent{chatEvent("p1", "hello")})
	if err := e.IngestReplay("replay-1", []string{"p2"}, []impl.ReplayEvent{killEvent("p2", "p2")}); !errors.Is(err, impl.ErrReplayExists) {
		t.Fatalf("duplicate replay error = %v, want ErrReplayExists", err)
	}
	record, ok := e.ReplayOf("replay-1")
	if !ok {
		t.Fatal("ReplayOf missed the ingested replay")
	}
	if !reflect.DeepEqual(record.Players, []string{"p1"}) {
		t.Fatalf("record players = %v, want [p1]", record.Players)
	}
	if len(record.Events) != 1 || record.Events[0].Text != "hello" {
		t.Fatalf("record events = %+v, want the original chat line", record.Events)
	}
	if record.ExportCount != 0 {
		t.Fatalf("export count = %d, want 0", record.ExportCount)
	}
}

func TestIngestReplayEnforcesMappingBudget(t *testing.T) {
	e := newIdentityExporter()
	players := []string{"p1", "p2", "p3", "p4", "p5"}
	if err := e.IngestReplay("replay-1", players, nil); !errors.Is(err, impl.ErrMappingBudget) {
		t.Fatalf("mapping budget error = %v, want ErrMappingBudget", err)
	}
	if stats := e.Stats(); stats.Replays != 0 {
		t.Fatalf("replays after rejected ingest = %d, want 0", stats.Replays)
	}
}

func TestIngestReplayEnforcesEventBudget(t *testing.T) {
	e := newIdentityExporter()
	events := []impl.ReplayEvent{
		chatEvent("p1", "a"),
		chatEvent("p1", "b"),
		chatEvent("p1", "c"),
		chatEvent("p1", "d"),
		chatEvent("p1", "e"),
	}
	if err := e.IngestReplay("replay-1", []string{"p1"}, events); !errors.Is(err, impl.ErrEventBudget) {
		t.Fatalf("event budget error = %v, want ErrEventBudget", err)
	}
	if stats := e.Stats(); stats.Replays != 0 {
		t.Fatalf("replays after rejected ingest = %d, want 0", stats.Replays)
	}
}

func TestExportRejectsUnknownReplayAndBlankRequest(t *testing.T) {
	e := newIdentityExporter()
	if _, err := e.Export("ghost", "R1"); !errors.Is(err, impl.ErrReplayUnknown) {
		t.Fatalf("unknown replay error = %v, want ErrReplayUnknown", err)
	}
	mustIngestReplay(t, e, "replay-1", []string{"p1"}, nil)
	if _, err := e.Export("replay-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if stats := e.Stats(); stats.Exports != 0 {
		t.Fatalf("exports after rejected requests = %d, want 0", stats.Exports)
	}
}

func TestExportRewritesChatAndKillReferences(t *testing.T) {
	e := newIdentityExporter()
	mustRegisterAlias(t, e, "p1", "A1")
	mustRegisterAlias(t, e, "p2", "A2")
	mustIngestReplay(t, e, "replay-1", []string{"p1", "p2"}, []impl.ReplayEvent{
		chatEvent("p1", "hello"),
		killEvent("p1", "p2"),
	})
	result := mustExportReplay(t, e, "replay-1", "R1")
	if result.Generation != 1 || result.FileID != "replay-1#1" {
		t.Fatalf("result = %+v, want generation 1 and file replay-1#1", result)
	}
	if len(result.Mapping) != 2 {
		t.Fatalf("mapping = %+v, want two entries", result.Mapping)
	}
	payload := string(result.Payload)
	if !strings.Contains(payload, "A1") || !strings.Contains(payload, "A2") {
		t.Fatalf("payload %q misses the replacement aliases", payload)
	}
	if strings.Contains(payload, "p1") || strings.Contains(payload, "p2") {
		t.Fatalf("payload %q still contains original player identifiers", payload)
	}
}

func TestExportRejectsUnmappedReference(t *testing.T) {
	e := newIdentityExporter()
	mustIngestReplay(t, e, "replay-1", []string{"p1"}, []impl.ReplayEvent{
		killEvent("p1", "ghost"),
	})
	if _, err := e.Export("replay-1", "R1"); !errors.Is(err, impl.ErrUnmappedIdentity) {
		t.Fatalf("unmapped reference error = %v, want ErrUnmappedIdentity", err)
	}
	if _, ok := e.Mapping("R1"); ok {
		t.Fatal("rejected export left a mapping behind")
	}
	if stats := e.Stats(); stats.Rejected != 1 || stats.Exports != 0 {
		t.Fatalf("stats after rejected export = %+v, want one rejection and no export", stats)
	}
}

func TestExportIsIdempotentPerRequest(t *testing.T) {
	e := newIdentityExporter()
	mustRegisterAlias(t, e, "p1", "A1")
	mustIngestReplay(t, e, "replay-1", []string{"p1"}, []impl.ReplayEvent{chatEvent("p1", "hello")})
	first := mustExportReplay(t, e, "replay-1", "R1")
	second := mustExportReplay(t, e, "replay-1", "R1")
	if first.FileID != second.FileID || first.Generation != second.Generation {
		t.Fatalf("repeated export = %+v, want %+v", second, first)
	}
	if string(first.Payload) != string(second.Payload) {
		t.Fatalf("repeated export payload changed: %q vs %q", second.Payload, first.Payload)
	}
	if !reflect.DeepEqual(first.Mapping, second.Mapping) {
		t.Fatalf("repeated export mapping = %+v, want %+v", second.Mapping, first.Mapping)
	}
	if stats := e.Stats(); stats.Exports != 1 {
		t.Fatalf("exports after repeated request = %d, want 1", stats.Exports)
	}
}

func TestExportRejectsRequestConflictingReplay(t *testing.T) {
	e := newIdentityExporter()
	mustIngestReplay(t, e, "replay-1", []string{"p1"}, nil)
	mustIngestReplay(t, e, "replay-2", []string{"p1"}, nil)
	mustExportReplay(t, e, "replay-1", "R1")
	if _, err := e.Export("replay-2", "R1"); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("conflicting request error = %v, want ErrRequestConflict", err)
	}
	if stats := e.Stats(); stats.Exports != 1 {
		t.Fatalf("exports after conflict = %d, want 1", stats.Exports)
	}
}

func TestMappingIsOrderedAndAliasOfWorks(t *testing.T) {
	e := newIdentityExporter()
	mustRegisterAlias(t, e, "z", "AZ")
	mustRegisterAlias(t, e, "a", "AA")
	mustIngestReplay(t, e, "replay-1", []string{"z", "a"}, nil)
	mustExportReplay(t, e, "replay-1", "R1")
	mapping, ok := e.Mapping("R1")
	if !ok || len(mapping) != 2 {
		t.Fatalf("Mapping = %+v/%v, want two entries", mapping, ok)
	}
	if mapping[0].PlayerID != "a" || mapping[1].PlayerID != "z" {
		t.Fatalf("mapping order = %+v, want a then z", mapping)
	}
	if alias, ok := e.AliasOf("R1", "z"); !ok || alias != "AZ" {
		t.Fatalf("AliasOf(z) = %q/%v, want AZ", alias, ok)
	}
	if _, ok := e.AliasOf("R1", "ghost"); ok {
		t.Fatal("AliasOf returned an alias for an unknown player")
	}
	if _, ok := e.Mapping("R2"); ok {
		t.Fatal("Mapping returned entries for an unknown request")
	}
}

func TestReplayOfReturnsIngestedRecord(t *testing.T) {
	e := newIdentityExporter()
	mustIngestReplay(t, e, "replay-1", []string{"p9", "p1"}, []impl.ReplayEvent{
		chatEvent("p9", "hello"),
		killEvent("p1", "p9"),
	})
	record, ok := e.ReplayOf("replay-1")
	if !ok {
		t.Fatal("ReplayOf missed the ingested replay")
	}
	if !reflect.DeepEqual(record.Players, []string{"p9", "p1"}) {
		t.Fatalf("record players = %v, want [p9 p1]", record.Players)
	}
	if len(record.Events) != 2 || record.Events[1].Kind != "kill" || record.Events[1].Target != "p9" {
		t.Fatalf("record events = %+v, want the original chat and kill records", record.Events)
	}
	if record.ExportCount != 0 {
		t.Fatalf("export count = %d, want 0 before any export", record.ExportCount)
	}
	if _, ok := e.ReplayOf("ghost"); ok {
		t.Fatal("ReplayOf returned a record for an unknown replay")
	}
}

func TestSnapshotRestorePreservesExports(t *testing.T) {
	e := newIdentityExporter()
	mustRegisterAlias(t, e, "p1", "A1")
	mustIngestReplay(t, e, "replay-1", []string{"p1", "p2"}, []impl.ReplayEvent{
		chatEvent("p1", "hello"),
	})
	first := mustExportReplay(t, e, "replay-1", "R1")
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newIdentityExporter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	mapping, ok := restored.Mapping("R1")
	if !ok || !reflect.DeepEqual(mapping, first.Mapping) {
		t.Fatalf("restored mapping = %+v/%v, want %+v", mapping, ok, first.Mapping)
	}
	record, ok := restored.ReplayOf("replay-1")
	if !ok || record.ExportCount != 1 {
		t.Fatalf("restored replay = %+v/%v, want the record with one export", record, ok)
	}
	if stats := restored.Stats(); stats != e.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), e.Stats())
	}
	again := mustExportReplay(t, restored, "replay-1", "R1")
	if again.FileID != first.FileID || again.Generation != first.Generation {
		t.Fatalf("export after restore = %+v, want %+v", again, first)
	}
	if stats := restored.Stats(); stats.Exports != 1 {
		t.Fatalf("exports after restored repeat = %d, want 1", stats.Exports)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	e := newIdentityExporter()
	mustIngestReplay(t, e, "replay-1", []string{"p1"}, nil)
	if err := e.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := e.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := e.ReplayOf("replay-1"); !ok {
		t.Fatal("replay missing after bad restore")
	}
	mustExportReplay(t, e, "replay-1", "R1")
}

func TestConcurrentSameRequestSingleExport(t *testing.T) {
	e := newIdentityExporter()
	mustRegisterAlias(t, e, "p1", "A1")
	mustIngestReplay(t, e, "replay-1", []string{"p1"}, []impl.ReplayEvent{chatEvent("p1", "hello")})
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.ExportResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := e.Export("replay-1", "R1")
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent export error = %v, want nil", err)
		}
	}
	for result := range results {
		if result.FileID != "replay-1#1" || result.Generation != 1 {
			t.Fatalf("concurrent result = %+v, want the single generation 1 result", result)
		}
	}
	if stats := e.Stats(); stats.Exports != 1 {
		t.Fatalf("exports after concurrent requests = %d, want 1", stats.Exports)
	}
}
