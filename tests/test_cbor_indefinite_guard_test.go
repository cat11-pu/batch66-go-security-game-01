package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch66-go-safety-vuln-03"
)

func defaultCborGuard() *impl.CborIndefiniteGuard {
	return impl.NewCborIndefiniteGuard(impl.CborGuardConfig{
		MaxDepth:        8,
		MaxChunks:       8,
		MaxDecodedBytes: 64,
		AllowedTags:     []uint64{0, 1, 2},
	})
}

func cborGuardWith(cfg impl.CborGuardConfig) *impl.CborIndefiniteGuard {
	return impl.NewCborIndefiniteGuard(cfg)
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

func definiteText(s string) []byte {
	return cat([]byte{byte(0x60 | len(s))}, []byte(s))
}

func definiteBytes(s string) []byte {
	return cat([]byte{byte(0x40 | len(s))}, []byte(s))
}

func indefiniteItem(major byte, chunks ...[]byte) []byte {
	out := []byte{major | 0x1F}
	for _, chunk := range chunks {
		out = append(out, chunk...)
	}
	return append(out, 0xFF)
}

func TestDecodeDefiniteScalars(t *testing.T) {
	g := defaultCborGuard()
	unsigned, err := g.Decode([]byte{0x05})
	if err != nil {
		t.Fatalf("Decode(uint) failed: %v", err)
	}
	if unsigned.Kind != impl.KindUnsigned || unsigned.Unsigned != 5 {
		t.Fatalf("unsigned = %+v, want kind unsigned and value 5", unsigned)
	}
	negative, err := g.Decode([]byte{0x21})
	if err != nil {
		t.Fatalf("Decode(negative) failed: %v", err)
	}
	if negative.Kind != impl.KindNegative || negative.Negative != -2 {
		t.Fatalf("negative = %+v, want kind negative and value -2", negative)
	}
	text, err := g.Decode(definiteText("hi"))
	if err != nil {
		t.Fatalf("Decode(text) failed: %v", err)
	}
	if text.Kind != impl.KindText || text.Text != "hi" || text.Indefinite {
		t.Fatalf("text = %+v, want definite text hi", text)
	}
	raw, err := g.Decode(definiteBytes("xy"))
	if err != nil {
		t.Fatalf("Decode(bytes) failed: %v", err)
	}
	if raw.Kind != impl.KindBytes || string(raw.Bytes) != "xy" {
		t.Fatalf("bytes = %+v, want bytes xy", raw)
	}
	truth, err := g.Decode([]byte{0xF5})
	if err != nil {
		t.Fatalf("Decode(true) failed: %v", err)
	}
	if truth.Kind != impl.KindSimple || truth.Simple != 21 {
		t.Fatalf("true = %+v, want simple value 21", truth)
	}
	null, err := g.Decode([]byte{0xF6})
	if err != nil {
		t.Fatalf("Decode(null) failed: %v", err)
	}
	if null.Kind != impl.KindSimple || null.Simple != 22 {
		t.Fatalf("null = %+v, want simple value 22", null)
	}
	if stats := g.Stats(); stats.Decodes != 6 || stats.Failures != 0 {
		t.Fatalf("stats = %+v, want six successful decodes", stats)
	}
}

func TestDecodeIndefiniteTextAndBytes(t *testing.T) {
	g := defaultCborGuard()
	textItem := indefiniteItem(0x60, definiteText("ab"), definiteText("c"))
	text, err := g.Decode(textItem)
	if err != nil {
		t.Fatalf("Decode(indefinite text) failed: %v", err)
	}
	if text.Kind != impl.KindText || text.Text != "abc" || !text.Indefinite {
		t.Fatalf("text = %+v, want indefinite text abc", text)
	}
	bytesItem := indefiniteItem(0x40, definiteBytes("x"), definiteBytes("yz"))
	raw, err := g.Decode(bytesItem)
	if err != nil {
		t.Fatalf("Decode(indefinite bytes) failed: %v", err)
	}
	if raw.Kind != impl.KindBytes || string(raw.Bytes) != "xyz" || !raw.Indefinite {
		t.Fatalf("bytes = %+v, want indefinite bytes xyz", raw)
	}
	chunks, err := g.Chunks(textItem)
	if err != nil || chunks != 2 {
		t.Fatalf("Chunks = %d/%v, want 2", chunks, err)
	}
	if stats := g.Stats(); stats.Chunks != 4 {
		t.Fatalf("chunk counter = %d, want 4", stats.Chunks)
	}
}

func TestDecodeIndefiniteArray(t *testing.T) {
	g := defaultCborGuard()
	item, err := g.Decode(indefiniteItem(0x80, []byte{0x01}, definiteText("a")))
	if err != nil {
		t.Fatalf("Decode(indefinite array) failed: %v", err)
	}
	if item.Kind != impl.KindArray || !item.Indefinite || len(item.Items) != 2 {
		t.Fatalf("array = %+v, want two indefinite items", item)
	}
	if item.Items[0].Kind != impl.KindUnsigned || item.Items[0].Unsigned != 1 {
		t.Fatalf("first item = %+v, want unsigned 1", item.Items[0])
	}
	if item.Items[1].Kind != impl.KindText || item.Items[1].Text != "a" {
		t.Fatalf("second item = %+v, want text a", item.Items[1])
	}
	if item.Depth != 1 || item.Items[1].Depth != 2 {
		t.Fatalf("depths = %d/%d, want 1 and 2", item.Depth, item.Items[1].Depth)
	}
}

func TestDecodeIndefiniteMap(t *testing.T) {
	g := defaultCborGuard()
	item, err := g.Decode(indefiniteItem(0xA0, definiteText("k"), []byte{0x01}))
	if err != nil {
		t.Fatalf("Decode(indefinite map) failed: %v", err)
	}
	if item.Kind != impl.KindMap || !item.Indefinite || len(item.Pairs) != 1 {
		t.Fatalf("map = %+v, want one indefinite pair", item)
	}
	if item.Pairs[0].Key.Kind != impl.KindText || item.Pairs[0].Key.Text != "k" {
		t.Fatalf("key = %+v, want text k", item.Pairs[0].Key)
	}
	if item.Pairs[0].Value.Kind != impl.KindUnsigned || item.Pairs[0].Value.Unsigned != 1 {
		t.Fatalf("value = %+v, want unsigned 1", item.Pairs[0].Value)
	}
}

func TestBreakAtTopLevelRejected(t *testing.T) {
	g := defaultCborGuard()
	if _, err := g.Decode([]byte{0xFF}); !errors.Is(err, impl.ErrMisplacedBreak) {
		t.Fatalf("top level break error = %v, want ErrMisplacedBreak", err)
	}
	if _, err := g.Validate([]byte{0xFF}); !errors.Is(err, impl.ErrMisplacedBreak) {
		t.Fatalf("Validate break error = %v, want ErrMisplacedBreak", err)
	}
}

func TestBreakInsideDefiniteContainerRejected(t *testing.T) {
	g := defaultCborGuard()
	if _, err := g.Decode(cat([]byte{0x82}, []byte{0x01}, []byte{0xFF})); !errors.Is(err, impl.ErrMisplacedBreak) {
		t.Fatalf("break in definite array error = %v, want ErrMisplacedBreak", err)
	}
	if _, err := g.Decode(cat([]byte{0xA1}, definiteText("k"), []byte{0xFF})); !errors.Is(err, impl.ErrMisplacedBreak) {
		t.Fatalf("break in definite map error = %v, want ErrMisplacedBreak", err)
	}
	if stats := g.Stats(); stats.Failures != 2 {
		t.Fatalf("failures = %d, want 2", stats.Failures)
	}
}

func TestUnregisteredTagRejected(t *testing.T) {
	g := defaultCborGuard()
	tagged := []byte{0xD8, 0x63, 0x00}
	if _, err := g.Decode(tagged); !errors.Is(err, impl.ErrUnknownTag) {
		t.Fatalf("unknown tag decode error = %v, want ErrUnknownTag", err)
	}
	if _, err := g.Validate(tagged); !errors.Is(err, impl.ErrUnknownTag) {
		t.Fatalf("unknown tag validate error = %v, want ErrUnknownTag", err)
	}
	if _, err := g.TagPath(tagged); !errors.Is(err, impl.ErrUnknownTag) {
		t.Fatalf("unknown tag path error = %v, want ErrUnknownTag", err)
	}
}

func TestAllowedTagRecordsPath(t *testing.T) {
	g := defaultCborGuard()
	item, err := g.Decode([]byte{0xC1, 0x00})
	if err != nil {
		t.Fatalf("Decode(tagged) failed: %v", err)
	}
	if item.Kind != impl.KindTagged || item.Tag != 1 || item.Inner == nil {
		t.Fatalf("tagged = %+v, want tag 1 with an inner item", item)
	}
	if item.Inner.Kind != impl.KindUnsigned || item.Inner.Unsigned != 0 {
		t.Fatalf("inner = %+v, want unsigned 0", item.Inner)
	}
	path, err := g.TagPath([]byte{0xC1, 0x00})
	if err != nil || !reflect.DeepEqual(path, []uint64{1}) {
		t.Fatalf("TagPath = %v/%v, want [1]", path, err)
	}
	if !g.IsAllowedTag(1) {
		t.Fatal("tag 1 must be allowed")
	}
	if g.IsAllowedTag(99) {
		t.Fatal("tag 99 must not be allowed")
	}
	if stats := g.Stats(); stats.TaggedValues != 1 {
		t.Fatalf("tagged values = %d, want 1", stats.TaggedValues)
	}
}

func TestMapKeyMustBeDefiniteScalar(t *testing.T) {
	g := defaultCborGuard()
	indefiniteKey := cat([]byte{0xBF}, indefiniteItem(0x60, definiteText("a")), []byte{0x01}, []byte{0xFF})
	if _, err := g.Decode(indefiniteKey); !errors.Is(err, impl.ErrInvalidMapKey) {
		t.Fatalf("indefinite key error = %v, want ErrInvalidMapKey", err)
	}
	arrayKey := cat([]byte{0xA1}, []byte{0x80}, []byte{0x01})
	if _, err := g.Decode(arrayKey); !errors.Is(err, impl.ErrInvalidMapKey) {
		t.Fatalf("array key error = %v, want ErrInvalidMapKey", err)
	}
	taggedKey := cat([]byte{0xA1}, []byte{0xC1}, []byte{0x00}, []byte{0x01})
	if _, err := g.Decode(taggedKey); !errors.Is(err, impl.ErrInvalidMapKey) {
		t.Fatalf("tagged key error = %v, want ErrInvalidMapKey", err)
	}
}

func TestDuplicateMapKeyRejected(t *testing.T) {
	g := defaultCborGuard()
	textKeys := cat([]byte{0xA2}, definiteText("a"), []byte{0x01}, definiteText("a"), []byte{0x02})
	if _, err := g.Decode(textKeys); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("duplicate text key error = %v, want ErrDuplicateKey", err)
	}
	numericKeys := cat([]byte{0xA2}, []byte{0x01}, []byte{0x00}, []byte{0x01}, []byte{0x00})
	if _, err := g.Decode(numericKeys); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("duplicate numeric key error = %v, want ErrDuplicateKey", err)
	}
}

func TestDepthLimitRejectsNestedContainers(t *testing.T) {
	g := cborGuardWith(impl.CborGuardConfig{
		MaxDepth:        2,
		MaxChunks:       8,
		MaxDecodedBytes: 64,
		AllowedTags:     []uint64{0, 1, 2},
	})
	tooDeep := cat([]byte{0x81}, []byte{0x81}, []byte{0x81}, []byte{0x00})
	if _, err := g.Decode(tooDeep); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("three nested arrays error = %v, want ErrDepthLimit", err)
	}
	within := cat([]byte{0x81}, []byte{0x81}, []byte{0x00})
	item, err := g.Decode(within)
	if err != nil {
		t.Fatalf("two nested arrays rejected: %v", err)
	}
	if item.Kind != impl.KindArray || len(item.Items) != 1 || item.Items[0].Kind != impl.KindArray {
		t.Fatalf("nested value = %+v, want two array levels", item)
	}
}

func TestChunkBudgetRejectsExcessChunks(t *testing.T) {
	g := cborGuardWith(impl.CborGuardConfig{
		MaxDepth:        8,
		MaxChunks:       2,
		MaxDecodedBytes: 64,
		AllowedTags:     []uint64{0, 1, 2},
	})
	tooMany := indefiniteItem(0x60, definiteText("a"), definiteText("b"), definiteText("c"))
	if _, err := g.Decode(tooMany); !errors.Is(err, impl.ErrChunkBudget) {
		t.Fatalf("three chunk error = %v, want ErrChunkBudget", err)
	}
	within := indefiniteItem(0x60, definiteText("a"), definiteText("b"))
	if _, err := g.Decode(within); err != nil {
		t.Fatalf("two chunk string rejected: %v", err)
	}
}

func TestDecodedByteBudget(t *testing.T) {
	g := cborGuardWith(impl.CborGuardConfig{
		MaxDepth:        8,
		MaxChunks:       8,
		MaxDecodedBytes: 4,
		AllowedTags:     []uint64{0, 1, 2},
	})
	if _, err := g.Decode(definiteText("abcdef")); !errors.Is(err, impl.ErrByteBudget) {
		t.Fatalf("six byte text error = %v, want ErrByteBudget", err)
	}
	if _, err := g.Decode(indefiniteItem(0x60, definiteText("abc"), definiteText("de"))); !errors.Is(err, impl.ErrByteBudget) {
		t.Fatalf("five chunked bytes error = %v, want ErrByteBudget", err)
	}
	if _, err := g.Decode(indefiniteItem(0x60, definiteText("abc"), definiteText("d"))); err != nil {
		t.Fatalf("four decoded bytes rejected: %v", err)
	}
}

func TestTruncatedAndTrailingData(t *testing.T) {
	g := defaultCborGuard()
	if _, err := g.Decode(nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty input error = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Decode([]byte{0x62, 'a'}); !errors.Is(err, impl.ErrTruncated) {
		t.Fatalf("short text error = %v, want ErrTruncated", err)
	}
	if _, err := g.Decode([]byte{0x18}); !errors.Is(err, impl.ErrTruncated) {
		t.Fatalf("short length error = %v, want ErrTruncated", err)
	}
	if _, err := g.Decode(cat([]byte{0x01}, []byte{0x02})); !errors.Is(err, impl.ErrTrailingBytes) {
		t.Fatalf("trailing data error = %v, want ErrTrailingBytes", err)
	}
}

func TestStatsResetAndSnapshotRestore(t *testing.T) {
	g := defaultCborGuard()
	if _, err := g.Decode(indefiniteItem(0x80, []byte{0x01}, []byte{0x02})); err != nil {
		t.Fatalf("Decode(array) failed: %v", err)
	}
	if _, err := g.Decode([]byte{0xC1, 0x00}); err != nil {
		t.Fatalf("Decode(tagged) failed: %v", err)
	}
	stats := g.Stats()
	if stats.Decodes != 2 || stats.Breaks != 1 || stats.TaggedValues != 1 || stats.MaxDepthSeen != 1 || stats.Chunks != 0 {
		t.Fatalf("stats = %+v, want two decodes, one break and one tagged value", stats)
	}
	g.Reset()
	if stats := g.Stats(); stats != (impl.CborGuardStats{}) {
		t.Fatalf("stats after Reset = %+v, want zero", stats)
	}
	if !g.IsAllowedTag(1) {
		t.Fatal("Reset dropped the registered tag set")
	}
	if _, err := g.Decode(indefiniteItem(0x60, definiteText("ab"), definiteText("cd"))); err != nil {
		t.Fatalf("Decode(text) failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := cborGuardWith(impl.CborGuardConfig{
		MaxDepth:        1,
		MaxChunks:       1,
		MaxDecodedBytes: 1,
		AllowedTags:     []uint64{9},
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if !restored.IsAllowedTag(1) || restored.IsAllowedTag(9) {
		t.Fatalf("restored tag set = %v, want the snapshot set", restored.Config().AllowedTags)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore([]byte("not a guard snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("stats after failed restore = %+v, want %+v", restored.Stats(), g.Stats())
	}
}
