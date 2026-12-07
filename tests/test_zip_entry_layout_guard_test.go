package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch66-go-safety-vuln-02"
)

type entrySpec struct {
	name         string
	method       uint16
	flags        uint16
	headerOffset int64
	dataOffset   int64
	compressed   int64
	uncompressed int64
}

func defaultZipGuard() *impl.ZipEntryLayoutGuard {
	return impl.NewZipEntryLayoutGuard(impl.ZipGuardConfig{
		MaxEntries:           8,
		MaxEntryUncompressed: 1000,
		MaxTotalUncompressed: 4000,
		MaxTotalRatio:        20,
		MaxNameSegments:      4,
	})
}

func buildImage(fileSize, centralOffset int64, specs ...entrySpec) impl.ArchiveImage {
	img := impl.ArchiveImage{FileSize: fileSize, CentralOffset: centralOffset}
	for _, spec := range specs {
		img.Central = append(img.Central, impl.CentralRecord{
			Name:             spec.name,
			Method:           spec.method,
			Flags:            spec.flags,
			HeaderOffset:     spec.headerOffset,
			CompressedSize:   spec.compressed,
			UncompressedSize: spec.uncompressed,
		})
		img.Locals = append(img.Locals, impl.LocalRecord{
			Name:           spec.name,
			Method:         spec.method,
			Flags:          spec.flags,
			HeaderOffset:   spec.headerOffset,
			DataOffset:     spec.dataOffset,
			CompressedSize: spec.compressed,
		})
	}
	return img
}

func twoEntryImage() impl.ArchiveImage {
	return buildImage(2000, 1500,
		entrySpec{name: "docs/a.txt", method: 8, headerOffset: 0, dataOffset: 64, compressed: 100, uncompressed: 200},
		entrySpec{name: "docs/b.txt", method: 8, headerOffset: 200, dataOffset: 264, compressed: 120, uncompressed: 240},
	)
}

func TestInspectRejectsInvalidConfig(t *testing.T) {
	img := twoEntryImage()
	bad := []impl.ZipGuardConfig{
		{MaxEntries: 0, MaxEntryUncompressed: 10, MaxTotalUncompressed: 10, MaxTotalRatio: 2, MaxNameSegments: 2},
		{MaxEntries: 2, MaxEntryUncompressed: 0, MaxTotalUncompressed: 10, MaxTotalRatio: 2, MaxNameSegments: 2},
		{MaxEntries: 2, MaxEntryUncompressed: 10, MaxTotalUncompressed: 0, MaxTotalRatio: 2, MaxNameSegments: 2},
		{MaxEntries: 2, MaxEntryUncompressed: 10, MaxTotalUncompressed: 10, MaxTotalRatio: 0.5, MaxNameSegments: 2},
		{MaxEntries: 2, MaxEntryUncompressed: 10, MaxTotalUncompressed: 10, MaxTotalRatio: 2, MaxNameSegments: 0},
	}
	for i, cfg := range bad {
		guard := impl.NewZipEntryLayoutGuard(cfg)
		if _, err := guard.Inspect(img); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	if _, err := defaultZipGuard().Inspect(img); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestInspectRejectsBadArchiveGeometry(t *testing.T) {
	guard := defaultZipGuard()
	empty := buildImage(0, 0)
	if _, err := guard.Inspect(empty); !errors.Is(err, impl.ErrBadArchive) {
		t.Fatalf("zero size archive error = %v, want ErrBadArchive", err)
	}
	negative := twoEntryImage()
	negative.CentralOffset = -1
	if _, err := guard.Inspect(negative); !errors.Is(err, impl.ErrBadArchive) {
		t.Fatalf("negative central offset error = %v, want ErrBadArchive", err)
	}
	pastEnd := twoEntryImage()
	pastEnd.CentralOffset = pastEnd.FileSize + 1
	if _, err := guard.Inspect(pastEnd); !errors.Is(err, impl.ErrBadArchive) {
		t.Fatalf("central offset past end error = %v, want ErrBadArchive", err)
	}
	noEntries := buildImage(2000, 1500)
	if _, err := guard.Inspect(noEntries); !errors.Is(err, impl.ErrBadArchive) {
		t.Fatalf("empty central directory error = %v, want ErrBadArchive", err)
	}
	specs := make([]entrySpec, 0, 9)
	for i := 0; i < 9; i++ {
		specs = append(specs, entrySpec{
			name:         "f" + string(rune('0'+i)),
			method:       8,
			headerOffset: int64(i * 100),
			dataOffset:   int64(i*100 + 30),
			compressed:   10,
			uncompressed: 20,
		})
	}
	tooMany := buildImage(4000, 3000, specs...)
	if _, err := guard.Inspect(tooMany); !errors.Is(err, impl.ErrBadArchive) {
		t.Fatalf("too many entries error = %v, want ErrBadArchive", err)
	}
}

func TestEntryMismatchRejectsWholeArchive(t *testing.T) {
	guard := defaultZipGuard()
	img := twoEntryImage()
	img.Locals[1].Name = "docs/evil.txt"
	names, err := guard.CheckConsistency(img)
	if !errors.Is(err, impl.ErrEntryMismatch) || names != nil {
		t.Fatalf("CheckConsistency = %v/%v, want ErrEntryMismatch with no names", names, err)
	}
	if _, err := guard.Inspect(img); !errors.Is(err, impl.ErrEntryMismatch) {
		t.Fatalf("Inspect name mismatch error = %v, want ErrEntryMismatch", err)
	}

	method := twoEntryImage()
	method.Locals[0].Method = 0
	if _, err := guard.Inspect(method); !errors.Is(err, impl.ErrEntryMismatch) {
		t.Fatalf("method mismatch error = %v, want ErrEntryMismatch", err)
	}

	flags := twoEntryImage()
	flags.Locals[0].Flags = 1
	if _, err := guard.Inspect(flags); !errors.Is(err, impl.ErrEntryMismatch) {
		t.Fatalf("flags mismatch error = %v, want ErrEntryMismatch", err)
	}

	missing := twoEntryImage()
	missing.Locals = missing.Locals[:1]
	if _, err := guard.Inspect(missing); !errors.Is(err, impl.ErrEntryMismatch) {
		t.Fatalf("missing local header error = %v, want ErrEntryMismatch", err)
	}
}

func TestDuplicateLocalHeaderRejects(t *testing.T) {
	guard := defaultZipGuard()
	img := twoEntryImage()
	duplicate := img.Locals[0]
	img.Locals = append(img.Locals, duplicate)
	if _, err := guard.CheckConsistency(img); !errors.Is(err, impl.ErrEntryMismatch) {
		t.Fatalf("duplicate local header error = %v, want ErrEntryMismatch", err)
	}
	if _, err := guard.Inspect(img); !errors.Is(err, impl.ErrEntryMismatch) {
		t.Fatalf("Inspect duplicate local error = %v, want ErrEntryMismatch", err)
	}
}

func TestDataRangeOutOfFileRejects(t *testing.T) {
	guard := defaultZipGuard()
	pastEnd := twoEntryImage()
	pastEnd.Central[1].CompressedSize = 1800
	pastEnd.Locals[1].CompressedSize = 1800
	if _, err := guard.Inspect(pastEnd); !errors.Is(err, impl.ErrEntryOutOfRange) {
		t.Fatalf("range past file end error = %v, want ErrEntryOutOfRange", err)
	}
	negative := twoEntryImage()
	negative.Locals[0].DataOffset = -4
	if _, err := guard.Inspect(negative); !errors.Is(err, impl.ErrEntryOutOfRange) {
		t.Fatalf("negative data offset error = %v, want ErrEntryOutOfRange", err)
	}
}

func TestOverlappingEntriesReject(t *testing.T) {
	guard := defaultZipGuard()
	img := buildImage(2000, 1500,
		entrySpec{name: "a.bin", method: 0, headerOffset: 0, dataOffset: 100, compressed: 100, uncompressed: 100},
		entrySpec{name: "b.bin", method: 0, headerOffset: 300, dataOffset: 150, compressed: 100, uncompressed: 100},
	)
	count, err := guard.CheckOverlaps(img)
	if !errors.Is(err, impl.ErrEntryOverlap) || count != 1 {
		t.Fatalf("CheckOverlaps = %d/%v, want one overlapping pair", count, err)
	}
	if _, err := guard.Inspect(img); !errors.Is(err, impl.ErrEntryOverlap) {
		t.Fatalf("Inspect overlap error = %v, want ErrEntryOverlap", err)
	}
	if plan := guard.Plan(); len(plan) != 0 {
		t.Fatalf("plan after overlap = %+v, want empty", plan)
	}
	if stats := guard.Stats(); stats.OverlapRejections != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one overlap rejection", stats)
	}
}

func TestAdjacentRangesAccepted(t *testing.T) {
	guard := defaultZipGuard()
	img := buildImage(2000, 1500,
		entrySpec{name: "a.bin", method: 0, headerOffset: 0, dataOffset: 100, compressed: 100, uncompressed: 100},
		entrySpec{name: "b.bin", method: 0, headerOffset: 300, dataOffset: 200, compressed: 100, uncompressed: 100},
	)
	count, err := guard.CheckOverlaps(img)
	if err != nil || count != 0 {
		t.Fatalf("CheckOverlaps = %d/%v, want no overlap", count, err)
	}
	if _, err := guard.Inspect(img); err != nil {
		t.Fatalf("adjacent ranges rejected: %v", err)
	}
}

func TestUnsafeNamesReject(t *testing.T) {
	guard := defaultZipGuard()
	for _, name := range []string{"", "../escape", "/etc/passwd", "a\\b", "C:/payload", "a//b", "./a"} {
		if err := guard.CheckName(name); !errors.Is(err, impl.ErrUnsafeName) {
			t.Fatalf("CheckName(%q) error = %v, want ErrUnsafeName", name, err)
		}
	}
	if err := guard.CheckName("docs/readme.txt"); err != nil {
		t.Fatalf("CheckName(valid) failed: %v", err)
	}
	img := twoEntryImage()
	img.Central[0].Name = "../evil"
	img.Locals[0].Name = "../evil"
	if _, err := guard.Inspect(img); !errors.Is(err, impl.ErrUnsafeName) {
		t.Fatalf("Inspect unsafe name error = %v, want ErrUnsafeName", err)
	}
}

func TestNameSegmentLimit(t *testing.T) {
	guard := impl.NewZipEntryLayoutGuard(impl.ZipGuardConfig{
		MaxEntries:           8,
		MaxEntryUncompressed: 1000,
		MaxTotalUncompressed: 4000,
		MaxTotalRatio:        20,
		MaxNameSegments:      2,
	})
	if err := guard.CheckName("a/b/c"); !errors.Is(err, impl.ErrUnsafeName) {
		t.Fatalf("three segment name error = %v, want ErrUnsafeName", err)
	}
	if err := guard.CheckName("a/b"); err != nil {
		t.Fatalf("two segment name rejected: %v", err)
	}
	img := buildImage(2000, 1500,
		entrySpec{name: "a/b/c", method: 0, headerOffset: 0, dataOffset: 64, compressed: 10, uncompressed: 20},
	)
	if _, err := guard.Inspect(img); !errors.Is(err, impl.ErrUnsafeName) {
		t.Fatalf("Inspect deep name error = %v, want ErrUnsafeName", err)
	}
}

func TestDuplicateEntryNamesReject(t *testing.T) {
	guard := defaultZipGuard()
	img := buildImage(2000, 1500,
		entrySpec{name: "same.txt", method: 0, headerOffset: 0, dataOffset: 64, compressed: 10, uncompressed: 20},
		entrySpec{name: "same.txt", method: 0, headerOffset: 200, dataOffset: 264, compressed: 10, uncompressed: 20},
	)
	if _, err := guard.Inspect(img); !errors.Is(err, impl.ErrDuplicateName) {
		t.Fatalf("duplicate name error = %v, want ErrDuplicateName", err)
	}
}

func TestEntryUncompressedBudget(t *testing.T) {
	guard := impl.NewZipEntryLayoutGuard(impl.ZipGuardConfig{
		MaxEntries:           8,
		MaxEntryUncompressed: 100,
		MaxTotalUncompressed: 1000,
		MaxTotalRatio:        20,
		MaxNameSegments:      4,
	})
	over := buildImage(2000, 1500,
		entrySpec{name: "big.bin", method: 0, headerOffset: 0, dataOffset: 64, compressed: 10, uncompressed: 101},
	)
	if _, err := guard.CheckBudget(over); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("per entry budget error = %v, want ErrBudgetExceeded", err)
	}
	if _, err := guard.Inspect(over); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("Inspect per entry budget error = %v, want ErrBudgetExceeded", err)
	}
	atLimit := buildImage(2000, 1500,
		entrySpec{name: "limit.bin", method: 0, headerOffset: 0, dataOffset: 64, compressed: 10, uncompressed: 100},
	)
	if _, err := guard.Inspect(atLimit); err != nil {
		t.Fatalf("entry at the limit rejected: %v", err)
	}
}

func TestTotalAndRatioBudget(t *testing.T) {
	total := impl.NewZipEntryLayoutGuard(impl.ZipGuardConfig{
		MaxEntries:           8,
		MaxEntryUncompressed: 100,
		MaxTotalUncompressed: 100,
		MaxTotalRatio:        20,
		MaxNameSegments:      4,
	})
	over := buildImage(2000, 1500,
		entrySpec{name: "a.bin", method: 0, headerOffset: 0, dataOffset: 64, compressed: 10, uncompressed: 60},
		entrySpec{name: "b.bin", method: 0, headerOffset: 200, dataOffset: 264, compressed: 10, uncompressed: 60},
	)
	if _, err := total.CheckBudget(over); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("total budget error = %v, want ErrBudgetExceeded", err)
	}
	ratio := impl.NewZipEntryLayoutGuard(impl.ZipGuardConfig{
		MaxEntries:           8,
		MaxEntryUncompressed: 100,
		MaxTotalUncompressed: 1000,
		MaxTotalRatio:        2,
		MaxNameSegments:      4,
	})
	compressedBomb := buildImage(2000, 1500,
		entrySpec{name: "a.bin", method: 0, headerOffset: 0, dataOffset: 64, compressed: 10, uncompressed: 30},
		entrySpec{name: "b.bin", method: 0, headerOffset: 200, dataOffset: 264, compressed: 10, uncompressed: 30},
	)
	if _, err := ratio.Inspect(compressedBomb); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("ratio budget error = %v, want ErrBudgetExceeded", err)
	}
	zeroCompressed := buildImage(2000, 1500,
		entrySpec{name: "empty-compressed.bin", method: 0, headerOffset: 0, dataOffset: 64, compressed: 0, uncompressed: 10},
	)
	if _, err := ratio.Inspect(zeroCompressed); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("zero compressed error = %v, want ErrBudgetExceeded", err)
	}
}

func TestInspectBuildsPlanAndReport(t *testing.T) {
	guard := defaultZipGuard()
	img := twoEntryImage()
	report, err := guard.Inspect(img)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if report.Entries != 2 || !reflect.DeepEqual(report.Names, []string{"docs/a.txt", "docs/b.txt"}) {
		t.Fatalf("report = %+v, want two names in central order", report)
	}
	if report.TotalCompressed != 220 || report.TotalUncompressed != 440 || report.Ratio != 2 || report.Overlaps != 0 {
		t.Fatalf("report totals = %+v, want 220 compressed, 440 uncompressed and ratio 2", report)
	}
	plan := guard.Plan()
	if len(plan) != 2 {
		t.Fatalf("plan length = %d, want 2", len(plan))
	}
	if plan[0].Name != "docs/a.txt" || plan[0].DataOffset != 64 || plan[0].CompressedSize != 100 || plan[0].UncompressedSize != 200 {
		t.Fatalf("plan[0] = %+v, want the first central entry", plan[0])
	}
	if plan[1].Name != "docs/b.txt" || plan[1].DataOffset != 264 {
		t.Fatalf("plan[1] = %+v, want the second central entry", plan[1])
	}
	if stats := guard.Stats(); stats.Inspected != 1 || stats.Accepted != 1 || stats.Rejected != 0 || stats.EntriesAccepted != 2 {
		t.Fatalf("stats = %+v, want one accepted inspection with two entries", stats)
	}
}

func TestFailedInspectKeepsPreviousPlan(t *testing.T) {
	guard := defaultZipGuard()
	if _, err := guard.Inspect(twoEntryImage()); err != nil {
		t.Fatalf("first Inspect failed: %v", err)
	}
	previous := guard.Plan()
	overlap := buildImage(2000, 1500,
		entrySpec{name: "a.bin", method: 0, headerOffset: 0, dataOffset: 100, compressed: 100, uncompressed: 100},
		entrySpec{name: "b.bin", method: 0, headerOffset: 300, dataOffset: 150, compressed: 100, uncompressed: 100},
	)
	if _, err := guard.Inspect(overlap); !errors.Is(err, impl.ErrEntryOverlap) {
		t.Fatalf("overlap inspect error = %v, want ErrEntryOverlap", err)
	}
	budget := buildImage(2000, 1500,
		entrySpec{name: "big.bin", method: 0, headerOffset: 0, dataOffset: 64, compressed: 10, uncompressed: 5000},
	)
	if _, err := guard.Inspect(budget); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("budget inspect error = %v, want ErrBudgetExceeded", err)
	}
	if plan := guard.Plan(); !reflect.DeepEqual(plan, previous) {
		t.Fatalf("plan after failures = %+v, want %+v", plan, previous)
	}
	stats := guard.Stats()
	if stats.Inspected != 3 || stats.Accepted != 1 || stats.Rejected != 2 || stats.OverlapRejections != 1 || stats.BudgetRejections != 1 {
		t.Fatalf("stats = %+v, want one accepted and two rejected inspections", stats)
	}
}

func TestSnapshotRestoreAndMalformedRestore(t *testing.T) {
	guard := defaultZipGuard()
	if _, err := guard.Inspect(twoEntryImage()); err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := defaultZipGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != guard.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), guard.Config())
	}
	if !reflect.DeepEqual(restored.Plan(), guard.Plan()) {
		t.Fatalf("restored plan = %+v, want %+v", restored.Plan(), guard.Plan())
	}
	if restored.Stats() != guard.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), guard.Stats())
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore([]byte("not a layout snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if !reflect.DeepEqual(restored.Plan(), guard.Plan()) {
		t.Fatalf("plan after failed restore = %+v, want %+v", restored.Plan(), guard.Plan())
	}
	if restored.Stats() != guard.Stats() {
		t.Fatalf("stats after failed restore = %+v, want %+v", restored.Stats(), guard.Stats())
	}
}
