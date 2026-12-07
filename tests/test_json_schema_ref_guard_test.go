package task

import (
	"encoding/hex"
	"errors"
	"testing"

	impl "gsb/batch66-go-safety-vuln-01"
)

func newGuard() *impl.JsonSchemaRefGuard {
	return impl.NewJsonSchemaRefGuard(impl.RefGuardConfig{
		MaxDepth:           8,
		MaxRefsPerDocument: 32,
		MaxSegments:        8,
	})
}

func newGuardWith(cfg impl.RefGuardConfig) *impl.JsonSchemaRefGuard {
	return impl.NewJsonSchemaRefGuard(cfg)
}

func mustLoad(t *testing.T, g *impl.JsonSchemaRefGuard, documentID string, raw string) string {
	t.Helper()
	digest, err := g.LoadDocument(documentID, []byte(raw))
	if err != nil {
		t.Fatalf("LoadDocument(%q) failed: %v", documentID, err)
	}
	return digest
}

func TestLoadDocumentRejectsBlankIDAndInvalidJSON(t *testing.T) {
	g := newGuard()
	if _, err := g.LoadDocument("", []byte(`{"a":1}`)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank document id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.LoadDocument("doc", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty payload error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.LoadDocument("doc", []byte(`{"a":`)); !errors.Is(err, impl.ErrInvalidDocument) {
		t.Fatalf("malformed json error = %v, want ErrInvalidDocument", err)
	}
	if _, err := g.ResolveDocument("doc"); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("resolve unloaded document error = %v, want ErrDocumentNotFound", err)
	}
}

func TestLoadDocumentReturnsStableDigest(t *testing.T) {
	g := newGuard()
	first := mustLoad(t, g, "doc", `{"a":{"type":"string"}}`)
	if len(first) != 64 {
		t.Fatalf("digest length = %d, want 64", len(first))
	}
	if _, err := hex.DecodeString(first); err != nil {
		t.Fatalf("digest %q is not hex: %v", first, err)
	}
	again := mustLoad(t, g, "doc", `{"a":{"type":"string"}}`)
	if again != first {
		t.Fatalf("digest changed between identical loads: %q vs %q", again, first)
	}
	changed := mustLoad(t, g, "doc", `{"a":{"type":"number"}}`)
	if changed == first {
		t.Fatalf("digest stayed %q after the content changed", first)
	}
}

func TestDigestOfAndInvalidate(t *testing.T) {
	g := newGuard()
	if _, ok := g.DigestOf("doc"); ok {
		t.Fatal("DigestOf reported an unloaded document")
	}
	digest := mustLoad(t, g, "doc", `{"a":{}}`)
	got, ok := g.DigestOf("doc")
	if !ok || got != digest {
		t.Fatalf("DigestOf = %q/%v, want %q", got, ok, digest)
	}
	if err := g.Invalidate("doc-missing"); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("invalidate unknown document error = %v, want ErrDocumentNotFound", err)
	}
	if err := g.Invalidate("doc"); err != nil {
		t.Fatalf("Invalidate(doc) failed: %v", err)
	}
	if _, ok := g.DigestOf("doc"); ok {
		t.Fatal("digest survived invalidation")
	}
	if _, err := g.ResolveDocument("doc"); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("resolve after invalidation error = %v, want ErrDocumentNotFound", err)
	}
}

func TestResolveRejectsExternalRefsWithoutFetch(t *testing.T) {
	g := newGuard()
	mustLoad(t, g, "scheme", `{"a":{"$ref":"https://example.invalid/schema.json#/x"}}`)
	if _, err := g.ResolveDocument("scheme"); !errors.Is(err, impl.ErrExternalRef) {
		t.Fatalf("https ref error = %v, want ErrExternalRef", err)
	}
	mustLoad(t, g, "sibling", `{"a":{"$ref":"other.json#/x"}}`)
	if _, err := g.ResolveDocument("sibling"); !errors.Is(err, impl.ErrExternalRef) {
		t.Fatalf("relative document ref error = %v, want ErrExternalRef", err)
	}
	mustLoad(t, g, "prefixed", `{"a":{"$ref":"urn:example#/x"}}`)
	if _, err := g.ResolveDocument("prefixed"); !errors.Is(err, impl.ErrExternalRef) {
		t.Fatalf("urn ref error = %v, want ErrExternalRef", err)
	}
	if stats := g.Stats(); stats.RejectedRefs != 3 {
		t.Fatalf("rejected refs = %d, want 3", stats.RejectedRefs)
	}
}

func TestResolveRejectsCycles(t *testing.T) {
	g := newGuard()
	mustLoad(t, g, "cycle", `{"a":{"$ref":"#/b"},"b":{"$ref":"#/a"}}`)
	if _, err := g.ResolveDocument("cycle"); !errors.Is(err, impl.ErrRefCycle) {
		t.Fatalf("cycle error = %v, want ErrRefCycle", err)
	}
	if stats := g.Stats(); stats.CycleRejections != 1 {
		t.Fatalf("cycle rejections = %d, want 1", stats.CycleRejections)
	}
	mustLoad(t, g, "self", `{"a":{"$ref":"#/a"}}`)
	if _, err := g.ResolveDocument("self"); !errors.Is(err, impl.ErrRefCycle) {
		t.Fatalf("self reference error = %v, want ErrRefCycle", err)
	}
}

func TestResolveRejectsMissingPointerTarget(t *testing.T) {
	g := newGuard()
	mustLoad(t, g, "missing", `{"a":{"$ref":"#/nope"}}`)
	if _, err := g.ResolveDocument("missing"); !errors.Is(err, impl.ErrRefNotFound) {
		t.Fatalf("missing key error = %v, want ErrRefNotFound", err)
	}
	mustLoad(t, g, "nested", `{"a":{"$ref":"#/b/x"},"b":{}}`)
	if _, err := g.ResolveDocument("nested"); !errors.Is(err, impl.ErrRefNotFound) {
		t.Fatalf("nested missing key error = %v, want ErrRefNotFound", err)
	}
	mustLoad(t, g, "index", `{"a":{"$ref":"#/b/3"},"b":[1]}`)
	if _, err := g.ResolveDocument("index"); !errors.Is(err, impl.ErrRefNotFound) {
		t.Fatalf("array index error = %v, want ErrRefNotFound", err)
	}
}

func TestResolveRejectsPointerThroughScalar(t *testing.T) {
	g := newGuard()
	mustLoad(t, g, "scalar", `{"a":{"$ref":"#/s/x"},"s":"text"}`)
	if _, err := g.ResolveDocument("scalar"); !errors.Is(err, impl.ErrRefNotFound) {
		t.Fatalf("pointer through string error = %v, want ErrRefNotFound", err)
	}
	mustLoad(t, g, "number", `{"a":{"$ref":"#/n/x"},"n":7}`)
	if _, err := g.ResolveDocument("number"); !errors.Is(err, impl.ErrRefNotFound) {
		t.Fatalf("pointer through number error = %v, want ErrRefNotFound", err)
	}
}

func TestPointerSegmentLimitRejectsDeepPath(t *testing.T) {
	g := newGuardWith(impl.RefGuardConfig{MaxDepth: 8, MaxRefsPerDocument: 32, MaxSegments: 2})
	mustLoad(t, g, "deep", `{"a":{"$ref":"#/a/b/c"}}`)
	if _, err := g.ResolveDocument("deep"); !errors.Is(err, impl.ErrBadPointer) {
		t.Fatalf("deep pointer error = %v, want ErrBadPointer", err)
	}
	mustLoad(t, g, "shallow", `{"a":{"$ref":"#/b/c"},"b":{"c":{}}}`)
	if _, err := g.ResolveDocument("shallow"); err != nil {
		t.Fatalf("two segment pointer must be accepted: %v", err)
	}
}

func TestDepthLimitRejectsDeepChain(t *testing.T) {
	g := newGuardWith(impl.RefGuardConfig{MaxDepth: 2, MaxRefsPerDocument: 32, MaxSegments: 8})
	mustLoad(t, g, "chain", `{"a":{"$ref":"#/b"},"b":{"$ref":"#/c"},"c":{"$ref":"#/d"},"d":{}}`)
	if _, err := g.ResolveDocument("chain"); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("deep chain error = %v, want ErrDepthLimit", err)
	}
	mustLoad(t, g, "within", `{"a":{"$ref":"#/b"},"b":{"$ref":"#/c"},"c":{}}`)
	if _, err := g.ResolveDocument("within"); err != nil {
		t.Fatalf("two level chain must be accepted: %v", err)
	}
}

func TestRefBudgetRejectsTooManyRefs(t *testing.T) {
	g := newGuardWith(impl.RefGuardConfig{MaxDepth: 8, MaxRefsPerDocument: 2, MaxSegments: 8})
	mustLoad(t, g, "budget", `{"a":{"$ref":"#/x"},"b":{"$ref":"#/y"},"c":{"$ref":"#/z"},"x":{},"y":{},"z":{}}`)
	if _, err := g.ResolveDocument("budget"); !errors.Is(err, impl.ErrRefBudget) {
		t.Fatalf("third ref error = %v, want ErrRefBudget", err)
	}
	mustLoad(t, g, "fits", `{"a":{"$ref":"#/x"},"b":{"$ref":"#/y"},"x":{},"y":{}}`)
	if _, err := g.ResolveDocument("fits"); err != nil {
		t.Fatalf("two refs must be accepted: %v", err)
	}
}

func TestResolveRefReturnsTargetNode(t *testing.T) {
	g := newGuard()
	mustLoad(t, g, "doc", `{"a":{"type":"string","enum":["x","y"]},"b":{"$ref":"#/a"}}`)
	target, err := g.ResolveRef("doc", "#/a")
	if err != nil {
		t.Fatalf("ResolveRef(#/a) failed: %v", err)
	}
	node, ok := target.(map[string]any)
	if !ok {
		t.Fatalf("target type = %T, want map[string]any", target)
	}
	if node["type"] != "string" {
		t.Fatalf("target type keyword = %v, want string", node["type"])
	}
	rootTarget, err := g.ResolveRef("doc", "#")
	if err != nil {
		t.Fatalf("ResolveRef(#) failed: %v", err)
	}
	root, ok := rootTarget.(map[string]any)
	if !ok || root["a"] == nil {
		t.Fatalf("root target = %T/%v, want the whole document", rootTarget, rootTarget)
	}
	if _, err := g.ResolveRef("doc", "https://example.invalid/x"); !errors.Is(err, impl.ErrExternalRef) {
		t.Fatalf("external single ref error = %v, want ErrExternalRef", err)
	}
	if _, err := g.ResolveRef("doc-missing", "#/a"); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("unknown document single ref error = %v, want ErrDocumentNotFound", err)
	}
}

func TestReportListsHopsAndStats(t *testing.T) {
	g := newGuard()
	digest := mustLoad(t, g, "doc", `{"a":{"$ref":"#/b"},"b":{"type":"object"}}`)
	report, err := g.ResolveDocument("doc")
	if err != nil {
		t.Fatalf("ResolveDocument failed: %v", err)
	}
	if report.DocumentID != "doc" || report.Digest != digest {
		t.Fatalf("report identity = %+v, want document doc with digest %q", report, digest)
	}
	if report.RefCount != 1 || report.MaxDepth != 1 || len(report.Hops) != 1 {
		t.Fatalf("report = %+v, want one hop at depth 1", report)
	}
	hop := report.Hops[0]
	if hop.Ref != "#/b" || hop.Target != "#/b" || hop.Depth != 1 {
		t.Fatalf("hop = %+v, want #/b to #/b at depth 1", hop)
	}
	stats := g.Stats()
	if stats.Documents != 1 || stats.Cached != 1 || stats.ResolvedRefs != 1 || stats.CacheMisses != 1 || stats.CacheHits != 0 {
		t.Fatalf("stats = %+v, want one document, one resolved ref and one cache miss", stats)
	}
}

func TestCacheHitsOnRepeatedResolveAndReloadInvalidates(t *testing.T) {
	g := newGuard()
	mustLoad(t, g, "doc", `{"a":{"$ref":"#/b"},"b":{}}`)
	if _, err := g.ResolveDocument("doc"); err != nil {
		t.Fatalf("first resolve failed: %v", err)
	}
	if _, err := g.ResolveDocument("doc"); err != nil {
		t.Fatalf("second resolve failed: %v", err)
	}
	stats := g.Stats()
	if stats.CacheHits != 1 || stats.CacheMisses != 1 {
		t.Fatalf("stats after repeated resolve = %+v, want one hit and one miss", stats)
	}
	mustLoad(t, g, "doc", `{"a":{"$ref":"#/b"},"b":{}}`)
	report, err := g.ResolveDocument("doc")
	if err != nil {
		t.Fatalf("resolve after identical reload failed: %v", err)
	}
	if stats := g.Stats(); stats.CacheHits != 2 || len(report.Hops) != 1 {
		t.Fatalf("stats after identical reload = %+v, want the cache kept", stats)
	}
	mustLoad(t, g, "doc", `{"a":{"$ref":"#/c"},"c":{}}`)
	report, err = g.ResolveDocument("doc")
	if err != nil {
		t.Fatalf("resolve after changed reload failed: %v", err)
	}
	if len(report.Hops) != 1 || report.Hops[0].Ref != "#/c" {
		t.Fatalf("hops after changed reload = %+v, want the new reference", report.Hops)
	}
	if stats := g.Stats(); stats.CacheHits != 2 || stats.CacheMisses != 2 {
		t.Fatalf("stats after changed reload = %+v, want a second cache miss", stats)
	}
}

func TestSnapshotRestorePreservesDocumentsAndCache(t *testing.T) {
	g := newGuard()
	mustLoad(t, g, "doc", `{"a":{"$ref":"#/b"},"b":{"type":"object"}}`)
	report, err := g.ResolveDocument("doc")
	if err != nil {
		t.Fatalf("ResolveDocument failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	digest, ok := restored.DigestOf("doc")
	if !ok || digest != report.Digest {
		t.Fatalf("restored digest = %q/%v, want %q", digest, ok, report.Digest)
	}
	replayed, err := restored.ResolveDocument("doc")
	if err != nil {
		t.Fatalf("resolve after restore failed: %v", err)
	}
	if replayed.RefCount != report.RefCount || len(replayed.Hops) != len(report.Hops) {
		t.Fatalf("replayed report = %+v, want %+v", replayed, report)
	}
	if stats := restored.Stats(); stats.CacheHits != g.Stats().CacheHits+1 {
		t.Fatalf("cache hits after restore = %d, want %d", stats.CacheHits, g.Stats().CacheHits+1)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newGuard()
	mustLoad(t, g, "doc", `{"a":{"$ref":"#/b"},"b":{}}`)
	if _, err := g.ResolveDocument("doc"); err != nil {
		t.Fatalf("ResolveDocument failed: %v", err)
	}
	before := g.Stats()
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("not a reference guard snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after failed restore = %+v, want %+v", after, before)
	}
	if _, ok := g.DigestOf("doc"); !ok {
		t.Fatal("document disappeared after failed restore")
	}
	report, err := g.ResolveDocument("doc")
	if err != nil || report.RefCount != 1 {
		t.Fatalf("resolve after failed restore = %+v/%v, want one reference", report, err)
	}
}
