package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch66-go-safety-vuln-10"
)

const normalizeBaseline = int64(1700000000)

func newNormalizer() *impl.ReproducibleBuildNormalizer {
	return impl.NewReproducibleBuildNormalizer(impl.NormalizeConfig{
		BuildRoot:     "/build/root",
		OwnerUID:      1000,
		GroupGID:      1000,
		AllowedModes:  []uint32{0o644},
		TimeBaseline:  normalizeBaseline,
		MaxTimeSkew:   3600,
		MaxEntries:    8,
		MaxPathLength: 64,
	})
}

func buildEntry(path string, digest string) impl.Entry {
	return impl.Entry{
		Path:   path,
		Size:   int64(len(digest)),
		Mode:   0o777,
		UID:    7,
		GID:    8,
		MTime:  normalizeBaseline + 60,
		Digest: digest,
	}
}

func declarationFrom(result impl.NormalizeResult) impl.Declaration {
	decl := impl.Declaration{RootDigest: result.Digest}
	for _, entry := range result.Entries {
		decl.Entries = append(decl.Entries, impl.EntryDecl{Path: entry.Path, Digest: entry.Digest})
	}
	return decl
}

func TestNormalizePathStripsRoot(t *testing.T) {
	n := newNormalizer()
	rel, err := n.NormalizePath("/build/root/a/b.txt")
	if err != nil {
		t.Fatalf("NormalizePath failed: %v", err)
	}
	if rel != "a/b.txt" {
		t.Fatalf("relative path = %q, want a/b.txt", rel)
	}
}

func TestNormalizePathRejectsOutsideRoot(t *testing.T) {
	n := newNormalizer()
	cases := []string{
		"/build/root",
		"/build/root/",
		"/build/root/a/../b",
		"/build/root/a//b",
		"/build/rootevil/x",
		"/etc/passwd",
		"relative/path",
	}
	for _, path := range cases {
		if _, err := n.NormalizePath(path); !errors.Is(err, impl.ErrPathOutsideRoot) {
			t.Fatalf("NormalizePath(%q) error = %v, want ErrPathOutsideRoot", path, err)
		}
	}
}

func TestNormalizeTimeClampsToBaseline(t *testing.T) {
	n := newNormalizer()
	for _, mtime := range []int64{normalizeBaseline, normalizeBaseline + 3600, normalizeBaseline - 3600} {
		got, err := n.NormalizeTime(mtime)
		if err != nil {
			t.Fatalf("NormalizeTime(%d) failed: %v", mtime, err)
		}
		if got != normalizeBaseline {
			t.Fatalf("NormalizeTime(%d) = %d, want baseline %d", mtime, got, normalizeBaseline)
		}
	}
}

func TestNormalizeTimeRejectsOutOfRange(t *testing.T) {
	n := newNormalizer()
	if _, err := n.NormalizeTime(normalizeBaseline + 3601); !errors.Is(err, impl.ErrTimeOutOfRange) {
		t.Fatalf("late time error = %v, want ErrTimeOutOfRange", err)
	}
	if _, err := n.NormalizeTime(normalizeBaseline - 3601); !errors.Is(err, impl.ErrTimeOutOfRange) {
		t.Fatalf("early time error = %v, want ErrTimeOutOfRange", err)
	}
}

func TestNormalizeModeKeepsAllowedBits(t *testing.T) {
	n := newNormalizer()
	mode, err := n.NormalizeMode(0o777)
	if err != nil {
		t.Fatalf("NormalizeMode failed: %v", err)
	}
	if mode != 0o644 {
		t.Fatalf("masked mode = %o, want 644", mode)
	}
	mode, err = n.NormalizeMode(0o600)
	if err != nil {
		t.Fatalf("NormalizeMode subset failed: %v", err)
	}
	if mode != 0o600 {
		t.Fatalf("subset mode = %o, want 600", mode)
	}
}

func TestNormalizeModeRejectsEmptyRemainder(t *testing.T) {
	n := newNormalizer()
	if _, err := n.NormalizeMode(0o111); !errors.Is(err, impl.ErrModeNotAllowed) {
		t.Fatalf("mode without allowed bits error = %v, want ErrModeNotAllowed", err)
	}
}

func TestNormalizeRejectsDuplicatePath(t *testing.T) {
	n := newNormalizer()
	entries := []impl.Entry{
		buildEntry("/build/root/a.txt", "digest-a"),
		buildEntry("/build/root/a.txt", "digest-b"),
	}
	if _, err := n.Normalize(entries); !errors.Is(err, impl.ErrDuplicatePath) {
		t.Fatalf("duplicate path error = %v, want ErrDuplicatePath", err)
	}
}

func TestNormalizeSortsByPathBytes(t *testing.T) {
	n := newNormalizer()
	entries := []impl.Entry{
		buildEntry("/build/root/b.txt", "digest-b"),
		buildEntry("/build/root/a.txt", "digest-a"),
		buildEntry("/build/root/c.txt", "digest-c"),
	}
	result, err := n.Normalize(entries)
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	if len(result.Entries) != 3 || result.Count != 3 {
		t.Fatalf("normalized entries = %d/%d, want 3/3", len(result.Entries), result.Count)
	}
	want := []string{"a.txt", "b.txt", "c.txt"}
	for i, path := range want {
		if result.Entries[i].Path != path {
			t.Fatalf("entry %d path = %q, want %q", i, result.Entries[i].Path, path)
		}
	}
}

func TestNormalizeRewritesRegistrationValues(t *testing.T) {
	n := newNormalizer()
	result, err := n.Normalize([]impl.Entry{buildEntry("/build/root/a.txt", "digest-a")})
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	if result.Count != 1 || len(result.Entries) != 1 {
		t.Fatalf("result count = %d/%d, want one entry", result.Count, len(result.Entries))
	}
	entry := result.Entries[0]
	if entry.Path != "a.txt" || entry.UID != 1000 || entry.GID != 1000 {
		t.Fatalf("normalized identity = %+v, want a.txt owned by 1000:1000", entry)
	}
	if entry.MTime != normalizeBaseline || entry.Mode != 0o644 {
		t.Fatalf("normalized time/mode = %d/%o, want baseline/644", entry.MTime, entry.Mode)
	}
	if entry.Digest != "digest-a" || entry.Size != int64(len("digest-a")) {
		t.Fatalf("normalized content = %+v, want digest-a with its size", entry)
	}
}

func TestNormalizeLimitsEnforced(t *testing.T) {
	n := newNormalizer()
	entries := make([]impl.Entry, 0, 9)
	for i := 0; i < 9; i++ {
		entries = append(entries, buildEntry("/build/root/f"+string(rune('a'+i))+".txt", "digest"))
	}
	if _, err := n.Normalize(entries); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("entry bound error = %v, want ErrLimitExceeded", err)
	}
	longPath := "/build/root/" + strings40()
	if _, err := n.Normalize([]impl.Entry{buildEntry(longPath, "digest")}); !errors.Is(err, impl.ErrPathTooLong) {
		t.Fatalf("path length bound error = %v, want ErrPathTooLong", err)
	}
}

func strings40() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	out := make([]byte, 80)
	for i := range out {
		out[i] = alphabet[i%len(alphabet)]
	}
	return string(out)
}

func TestNormalizeIsDeterministic(t *testing.T) {
	n := newNormalizer()
	first := []impl.Entry{
		buildEntry("/build/root/b.txt", "digest-b"),
		buildEntry("/build/root/a.txt", "digest-a"),
	}
	second := []impl.Entry{
		buildEntry("/build/root/a.txt", "digest-a"),
		buildEntry("/build/root/b.txt", "digest-b"),
	}
	second[0].MTime = normalizeBaseline - 120
	second[1].MTime = normalizeBaseline + 240
	firstResult, err := n.Normalize(first)
	if err != nil {
		t.Fatalf("first Normalize failed: %v", err)
	}
	secondResult, err := n.Normalize(second)
	if err != nil {
		t.Fatalf("second Normalize failed: %v", err)
	}
	if firstResult.Digest != secondResult.Digest {
		t.Fatalf("digests differ: %q vs %q", firstResult.Digest, secondResult.Digest)
	}
	if !reflect.DeepEqual(firstResult.Entries, secondResult.Entries) {
		t.Fatalf("normalized entries differ: %+v vs %+v", firstResult.Entries, secondResult.Entries)
	}
}

func TestCheckAcceptsMatchingDeclaration(t *testing.T) {
	n := newNormalizer()
	entries := []impl.Entry{
		buildEntry("/build/root/a.txt", "digest-a"),
		buildEntry("/build/root/b.txt", "digest-b"),
	}
	result, err := n.Normalize(entries)
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	mismatch, err := n.Check(entries, declarationFrom(result))
	if err != nil {
		t.Fatalf("Check matching declaration error = %v, want nil", err)
	}
	if mismatch != (impl.Mismatch{}) {
		t.Fatalf("mismatch = %+v, want zero value", mismatch)
	}
	if stats := n.Stats(); stats.Mismatches != 0 {
		t.Fatalf("mismatch counter = %d, want 0", stats.Mismatches)
	}
}

func TestCheckReportsFirstMismatch(t *testing.T) {
	n := newNormalizer()
	entries := []impl.Entry{
		buildEntry("/build/root/a.txt", "digest-a"),
		buildEntry("/build/root/b.txt", "digest-b"),
		buildEntry("/build/root/c.txt", "digest-c"),
	}
	result, err := n.Normalize(entries)
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	decl := declarationFrom(result)
	for i := range decl.Entries {
		if decl.Entries[i].Path == "b.txt" {
			decl.Entries[i].Digest = "wrong-b"
		}
		if decl.Entries[i].Path == "c.txt" {
			decl.Entries[i].Digest = "wrong-c"
		}
	}
	mismatch, err := n.Check(entries, decl)
	if !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("entry mismatch error = %v, want ErrDigestMismatch", err)
	}
	if mismatch.Path != "b.txt" || mismatch.Expected != "wrong-b" || mismatch.Actual != "digest-b" {
		t.Fatalf("first mismatch = %+v, want b.txt wrong-b vs digest-b", mismatch)
	}
	decl = declarationFrom(result)
	decl.RootDigest = "0000000000000000000000000000000000000000000000000000000000000000"
	mismatch, err = n.Check(entries, decl)
	if !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("root mismatch error = %v, want ErrDigestMismatch", err)
	}
	if mismatch.Path != "" || mismatch.Actual != result.Digest {
		t.Fatalf("root mismatch = %+v, want empty path and actual %q", mismatch, result.Digest)
	}
	if stats := n.Stats(); stats.Mismatches < 2 {
		t.Fatalf("mismatch counter = %d, want at least 2", stats.Mismatches)
	}
}

func TestSnapshotRestoreKeepsConfigAndStats(t *testing.T) {
	n := newNormalizer()
	entries := []impl.Entry{buildEntry("/build/root/a.txt", "digest-a")}
	if _, err := n.Normalize(entries); err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	data, err := n.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewReproducibleBuildNormalizer(impl.NormalizeConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), n.Config()) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), n.Config())
	}
	if restored.Stats() != n.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), n.Stats())
	}
}

func TestRestoreRejectsMalformedKeepingState(t *testing.T) {
	n := newNormalizer()
	if _, err := n.Normalize([]impl.Entry{buildEntry("/build/root/a.txt", "digest-a")}); err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	before := n.Stats()
	if err := n.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := n.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if n.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", n.Stats(), before)
	}
	if !reflect.DeepEqual(n.Config(), newNormalizer().Config()) {
		t.Fatalf("config after malformed restore = %+v, want unchanged", n.Config())
	}
}
