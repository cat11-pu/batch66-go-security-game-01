package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	impl "gsb/batch66-go-safety-vuln-09"
)

func chunkDigest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func manifestRoot(specs []impl.ChunkSpec) string {
	var joined strings.Builder
	for _, spec := range specs {
		joined.WriteString(spec.Digest)
	}
	sum := sha256.Sum256([]byte(joined.String()))
	return hex.EncodeToString(sum[:])
}

func newManifest(fileSize, chunkSize int, payloads [][]byte) impl.Manifest {
	specs := make([]impl.ChunkSpec, len(payloads))
	for i, payload := range payloads {
		specs[i] = impl.ChunkSpec{Index: i, Length: len(payload), Digest: chunkDigest(payload)}
	}
	return impl.Manifest{
		FileSize:    fileSize,
		ChunkSize:   chunkSize,
		TotalChunks: len(payloads),
		Chunks:      specs,
		RootDigest:  manifestRoot(specs),
	}
}

func payloadFetcher(payloads [][]byte) impl.Fetcher {
	return func(index, attempt int) ([]byte, error) {
		if index < 0 || index >= len(payloads) {
			return nil, fmt.Errorf("chunk %d is not available", index)
		}
		return payloads[index], nil
	}
}

func TestParseManifestRejectsMalformed(t *testing.T) {
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{})
	if _, err := v.ParseManifest(nil); !errors.Is(err, impl.ErrBadManifest) {
		t.Fatalf("nil manifest error = %v, want ErrBadManifest", err)
	}
	if _, err := v.ParseManifest([]byte("{")); !errors.Is(err, impl.ErrBadManifest) {
		t.Fatalf("truncated manifest error = %v, want ErrBadManifest", err)
	}
	if _, err := v.ParseManifest([]byte(`{"file_size":-1,"chunk_size":0}`)); !errors.Is(err, impl.ErrBadManifest) {
		t.Fatalf("nonsensical manifest error = %v, want ErrBadManifest", err)
	}
}

func TestParseManifestReadsFields(t *testing.T) {
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{})
	digest := strings.Repeat("a", 64)
	raw := `{"file_size":2048,"chunk_size":1024,"total_chunks":2,"chunks":[` +
		`{"index":0,"length":1024,"digest":"` + digest + `"},` +
		`{"index":1,"length":1024,"digest":"` + digest + `"}],` +
		`"root_digest":"` + digest + `"}`
	m, err := v.ParseManifest([]byte(raw))
	if err != nil {
		t.Fatalf("ParseManifest failed: %v", err)
	}
	if m.FileSize != 2048 || m.ChunkSize != 1024 || m.TotalChunks != 2 {
		t.Fatalf("manifest shape = %+v, want file 2048, chunk 1024, total 2", m)
	}
	if len(m.Chunks) != 2 || m.Chunks[1].Index != 1 || m.Chunks[0].Length != 1024 {
		t.Fatalf("manifest chunks = %+v, want two entries with declared lengths", m.Chunks)
	}
	if m.RootDigest != digest {
		t.Fatalf("root digest = %q, want %q", m.RootDigest, digest)
	}
}

func TestManifestCountMustMatchDerived(t *testing.T) {
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{})
	payloads := make([][]byte, 3)
	for i := range payloads {
		payloads[i] = make([]byte, 1024)
	}
	m := newManifest(2048, 1024, payloads)
	if err := v.ValidateManifest(m); !errors.Is(err, impl.ErrChunkCountMismatch) {
		t.Fatalf("oversized chunk count error = %v, want ErrChunkCountMismatch", err)
	}
}

func TestManifestExtraEntriesRejected(t *testing.T) {
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{})
	payloads := [][]byte{make([]byte, 1024), make([]byte, 1024), make([]byte, 1024)}
	m := newManifest(2048, 1024, payloads)
	m.TotalChunks = 2
	if err := v.ValidateManifest(m); !errors.Is(err, impl.ErrChunkCountMismatch) {
		t.Fatalf("extra chunk entry error = %v, want ErrChunkCountMismatch", err)
	}
}

func TestCoverageGapRejected(t *testing.T) {
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{})
	m := newManifest(3072, 1024, [][]byte{make([]byte, 1024), make([]byte, 1024), make([]byte, 1024)})
	m.Chunks[2].Index = 3
	if err := v.ValidateManifest(m); !errors.Is(err, impl.ErrChunkCoverage) {
		t.Fatalf("gap coverage error = %v, want ErrChunkCoverage", err)
	}
}

func TestCoverageOutOfOrderRejected(t *testing.T) {
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{})
	m := newManifest(3072, 1024, [][]byte{make([]byte, 1024), make([]byte, 1024), make([]byte, 1024)})
	m.Chunks[0].Index = 1
	m.Chunks[1].Index = 0
	if err := v.ValidateManifest(m); !errors.Is(err, impl.ErrChunkCoverage) {
		t.Fatalf("out-of-order coverage error = %v, want ErrChunkCoverage", err)
	}
}

func TestManifestLimitsEnforced(t *testing.T) {
	payloads := [][]byte{make([]byte, 1024), make([]byte, 1024)}
	m := newManifest(2048, 1024, payloads)

	small := impl.NewChunkManifestVerifier(impl.VerifyConfig{MaxChunks: 1})
	if err := small.ValidateManifest(m); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("chunk count bound error = %v, want ErrLimitExceeded", err)
	}

	narrow := impl.NewChunkManifestVerifier(impl.VerifyConfig{MaxChunkSize: 512})
	if err := narrow.ValidateManifest(m); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("chunk size bound error = %v, want ErrLimitExceeded", err)
	}
}

func TestVerifyChunkChecksDigestAndLength(t *testing.T) {
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{})
	payload := []byte("first-chunk-contents")
	m := newManifest(len(payload), len(payload), [][]byte{payload})
	if err := v.VerifyChunk(m, 0, payload); err != nil {
		t.Fatalf("VerifyChunk good payload error = %v, want nil", err)
	}
	if err := v.VerifyChunk(m, 0, []byte("first-chunk-contentz")); !errors.Is(err, impl.ErrChunkLength) {
		t.Fatalf("VerifyChunk wrong length error = %v, want ErrChunkLength", err)
	}
	if err := v.VerifyChunk(m, 0, []byte("second-chunk-contents")); !errors.Is(err, impl.ErrChunkDigest) {
		t.Fatalf("VerifyChunk wrong digest error = %v, want ErrChunkDigest", err)
	}
}

func TestFetchAndVerifyAcceptsCompleteCoverage(t *testing.T) {
	payloads := [][]byte{[]byte("chunk-zero"), []byte("chunk-one!")}
	m := newManifest(20, 10, payloads)
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{MaxFetchAttempts: 3})
	if err := v.BindSignature(m.RootDigest, "sig-root-1"); err != nil {
		t.Fatalf("BindSignature failed: %v", err)
	}
	result, err := v.FetchAndVerify(m, payloadFetcher(payloads))
	if err != nil {
		t.Fatalf("FetchAndVerify failed: %v", err)
	}
	if !result.Accepted || result.Chunks != 2 || result.Fetches != 2 {
		t.Fatalf("result = %+v, want accepted with two chunks and two fetches", result)
	}
	if result.RootDigest != m.RootDigest || result.Signature != "sig-root-1" {
		t.Fatalf("result root/signature = %q/%q, want %q/sig-root-1", result.RootDigest, result.Signature, m.RootDigest)
	}
	if stats := v.Stats(); stats.Accepted != 1 || stats.Fetches != 2 {
		t.Fatalf("stats = %+v, want one acceptance and two fetches", stats)
	}
}

func TestFetchRefetchesOnlyBadChunk(t *testing.T) {
	payloads := [][]byte{[]byte("chunk-zero"), []byte("chunk-one!")}
	m := newManifest(20, 10, payloads)
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{MaxFetchAttempts: 3})
	if err := v.BindSignature(m.RootDigest, "sig-root-1"); err != nil {
		t.Fatalf("BindSignature failed: %v", err)
	}
	attempts := make(map[int]int)
	fetch := func(index, attempt int) ([]byte, error) {
		attempts[index] = attempts[index] + 1
		if index == 1 && attempts[index] == 1 {
			return []byte("chunk-one?"), nil
		}
		return payloads[index], nil
	}
	result, err := v.FetchAndVerify(m, fetch)
	if err != nil {
		t.Fatalf("FetchAndVerify failed: %v", err)
	}
	if !result.Accepted || result.Fetches != 3 {
		t.Fatalf("result = %+v, want accepted after three fetches", result)
	}
	if attempts[0] != 1 || attempts[1] != 2 {
		t.Fatalf("attempts = %v, want chunk 0 fetched once and chunk 1 twice", attempts)
	}
}

func TestFetchAttemptsBoundRejects(t *testing.T) {
	payloads := [][]byte{[]byte("chunk-zero")}
	m := newManifest(10, 10, payloads)
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{MaxFetchAttempts: 2})
	if err := v.BindSignature(m.RootDigest, "sig-root-1"); err != nil {
		t.Fatalf("BindSignature failed: %v", err)
	}
	calls := 0
	fetch := func(index, attempt int) ([]byte, error) {
		calls++
		return []byte("chunk-zer0"), nil
	}
	if _, err := v.FetchAndVerify(m, fetch); !errors.Is(err, impl.ErrFetchLimit) {
		t.Fatalf("attempt bound error = %v, want ErrFetchLimit", err)
	}
	if calls != 2 {
		t.Fatalf("fetch calls = %d, want 2", calls)
	}
}

func TestDerivedRootMustMatchDeclaredRoot(t *testing.T) {
	payloads := [][]byte{[]byte("chunk-zero"), []byte("chunk-one!")}
	m := newManifest(20, 10, payloads)
	m.RootDigest = strings.Repeat("0", 64)
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{MaxFetchAttempts: 2})
	if err := v.BindSignature(m.RootDigest, "sig-root-1"); err != nil {
		t.Fatalf("BindSignature failed: %v", err)
	}
	if _, err := v.FetchAndVerify(m, payloadFetcher(payloads)); !errors.Is(err, impl.ErrRootDigest) {
		t.Fatalf("root digest error = %v, want ErrRootDigest", err)
	}
	if stats := v.Stats(); stats.Accepted != 0 {
		t.Fatalf("stats after root mismatch = %+v, want no acceptance", stats)
	}
}

func TestSignatureBindingMustMatch(t *testing.T) {
	payloads := [][]byte{[]byte("chunk-zero")}
	m := newManifest(10, 10, payloads)
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{MaxFetchAttempts: 2})
	if err := v.BindSignature(strings.Repeat("b", 64), "sig-other"); err != nil {
		t.Fatalf("BindSignature failed: %v", err)
	}
	if _, err := v.FetchAndVerify(m, payloadFetcher(payloads)); !errors.Is(err, impl.ErrRootSignature) {
		t.Fatalf("unbound root error = %v, want ErrRootSignature", err)
	}
	if err := v.BindSignature("not-a-digest", "sig-root-1"); !errors.Is(err, impl.ErrRootSignature) {
		t.Fatalf("bad binding error = %v, want ErrRootSignature", err)
	}
}

func TestAssembleIsAtomic(t *testing.T) {
	payloads := [][]byte{[]byte("chunk-zero"), []byte("chunk-one!")}
	m := newManifest(20, 10, payloads)
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{MaxFetchAttempts: 2})
	if err := v.BindSignature(m.RootDigest, "sig-root-1"); err != nil {
		t.Fatalf("BindSignature failed: %v", err)
	}
	data, err := v.Assemble(m, payloadFetcher(payloads))
	if err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}
	if string(data) != string(payloads[0])+string(payloads[1]) {
		t.Fatalf("assembled data = %q, want the concatenation of both chunks", data)
	}
	broken := [][]byte{payloads[0], []byte("chunk-one?")}
	data, err = v.Assemble(m, payloadFetcher(broken))
	if !errors.Is(err, impl.ErrChunkDigest) {
		t.Fatalf("Assemble broken chunk error = %v, want ErrChunkDigest", err)
	}
	if data != nil {
		t.Fatalf("assembled data on failure = %q, want nil", data)
	}
}

func TestSnapshotRestoreKeepsBindingAndStats(t *testing.T) {
	payload := []byte("chunk-zero")
	m := newManifest(10, 10, [][]byte{payload})
	v := impl.NewChunkManifestVerifier(impl.VerifyConfig{MaxChunks: 8, MaxFetchAttempts: 2})
	if err := v.BindSignature(m.RootDigest, "sig-root-1"); err != nil {
		t.Fatalf("BindSignature failed: %v", err)
	}
	if _, err := v.FetchAndVerify(m, payloadFetcher([][]byte{payload})); err != nil {
		t.Fatalf("FetchAndVerify failed: %v", err)
	}
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewChunkManifestVerifier(impl.VerifyConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != v.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), v.Config())
	}
	root, sig, ok := restored.BoundSignature()
	if !ok || root != m.RootDigest || sig != "sig-root-1" {
		t.Fatalf("restored binding = %q/%q/%v, want %q/sig-root-1/true", root, sig, ok, m.RootDigest)
	}
	if restored.Stats() != v.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), v.Stats())
	}
	if err := restored.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, _, ok := restored.BoundSignature(); !ok {
		t.Fatal("malformed restore cleared the existing signature binding")
	}
}
