package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch66-go-safety-vuln-04"
)

func guardDecl() impl.TypeDecl {
	return impl.TypeDecl{
		TypeID:   "type-1",
		TypeName: "record-one",
		Fields: []impl.FieldSpec{
			{Name: "id", Kind: impl.KindInt},
			{Name: "label", Kind: impl.KindString},
		},
	}
}

func guardNode(decl bool) impl.WireNode {
	node := impl.WireNode{
		TypeID: "type-1",
		Fields: []impl.FieldValue{
			{Name: "id", Kind: impl.KindInt, Int: 7},
			{Name: "label", Kind: impl.KindString, Text: "alpha"},
		},
	}
	if decl {
		d := guardDecl()
		node.Decl = &d
	}
	return node
}

func TestNewGuardConfigAndStats(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 8, MaxDepth: 3, MaxValueBytes: 64})
	if got := g.Config(); got.MaxTypes != 8 || got.MaxDepth != 3 || got.MaxValueBytes != 64 {
		t.Fatalf("Config() = %+v, want the construction budgets", got)
	}
	decl := guardDecl()
	if err := g.RegisterType(decl); err != nil {
		t.Fatalf("RegisterType() error = %v, want nil", err)
	}
	if got := g.TypeCount(); got != 1 {
		t.Fatalf("TypeCount() = %d, want 1", got)
	}
	found, ok := g.LookupType(decl.TypeID)
	if !ok {
		t.Fatal("LookupType() missed the registered type")
	}
	if !reflect.DeepEqual(found, decl) {
		t.Fatalf("LookupType() = %+v, want %+v", found, decl)
	}
	if stats := g.Stats(); stats.RegisteredTypes != 1 || stats.DecodedValues != 0 || stats.RejectedStreams != 0 {
		t.Fatalf("Stats() = %+v, want one registered type and no counters", stats)
	}
}

func TestRegisterTypeValidates(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4})
	cases := []impl.TypeDecl{
		{TypeID: "", TypeName: "record", Fields: []impl.FieldSpec{{Name: "id", Kind: impl.KindInt}}},
		{TypeID: "type-1", TypeName: "", Fields: []impl.FieldSpec{{Name: "id", Kind: impl.KindInt}}},
		{TypeID: "type-1", TypeName: "record", Fields: nil},
		{TypeID: "type-1", TypeName: "record", Fields: []impl.FieldSpec{{Name: "", Kind: impl.KindInt}}},
		{TypeID: "type-1", TypeName: "record", Fields: []impl.FieldSpec{{Name: "id", Kind: impl.KindInt}, {Name: "id", Kind: impl.KindString}}},
		{TypeID: "type-1", TypeName: "record", Fields: []impl.FieldSpec{{Name: "id", Kind: "float"}}},
	}
	for i, decl := range cases {
		if err := g.RegisterType(decl); !errors.Is(err, impl.ErrInvalidDeclaration) {
			t.Fatalf("case %d: RegisterType() error = %v, want ErrInvalidDeclaration", i, err)
		}
	}
	if got := g.TypeCount(); got != 0 {
		t.Fatalf("TypeCount() after rejected declarations = %d, want 0", got)
	}
}

func TestRegisterTypeRejectsConflict(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4})
	decl := guardDecl()
	if err := g.RegisterType(decl); err != nil {
		t.Fatalf("RegisterType() error = %v, want nil", err)
	}
	changed := decl
	changed.Fields = append([]impl.FieldSpec{}, decl.Fields...)
	changed.Fields[1].Kind = impl.KindBool
	if err := g.RegisterType(changed); !errors.Is(err, impl.ErrTypeConflict) {
		t.Fatalf("conflicting RegisterType() error = %v, want ErrTypeConflict", err)
	}
	if got := g.TypeCount(); got != 1 {
		t.Fatalf("TypeCount() after conflict = %d, want 1", got)
	}
}

func TestRegisterTypeIsIdempotent(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4})
	decl := guardDecl()
	if err := g.RegisterType(decl); err != nil {
		t.Fatalf("first RegisterType() error = %v, want nil", err)
	}
	if err := g.RegisterType(decl); err != nil {
		t.Fatalf("second RegisterType() error = %v, want nil", err)
	}
	if got := g.TypeCount(); got != 1 {
		t.Fatalf("TypeCount() = %d, want 1 for one signature", got)
	}
	if _, ok := g.LookupType("type-ghost"); ok {
		t.Fatal("LookupType() reported an unregistered identifier")
	}
}

func TestRegisterTypeHonorsBudget(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 2})
	first := guardDecl()
	second := impl.TypeDecl{TypeID: "type-2", TypeName: "record-two", Fields: []impl.FieldSpec{{Name: "ok", Kind: impl.KindBool}}}
	third := impl.TypeDecl{TypeID: "type-3", TypeName: "record-three", Fields: []impl.FieldSpec{{Name: "data", Kind: impl.KindBytes}}}
	if err := g.RegisterType(first); err != nil {
		t.Fatalf("first RegisterType() error = %v, want nil", err)
	}
	if err := g.RegisterType(second); err != nil {
		t.Fatalf("second RegisterType() error = %v, want nil", err)
	}
	if err := g.RegisterType(third); !errors.Is(err, impl.ErrRegistryFull) {
		t.Fatalf("third RegisterType() error = %v, want ErrRegistryFull", err)
	}
	if got := g.TypeCount(); got != 2 {
		t.Fatalf("TypeCount() = %d, want the configured bound 2", got)
	}
}

func TestDecodeStreamHappyPath(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4, MaxValueBytes: 64})
	if err := g.RegisterType(guardDecl()); err != nil {
		t.Fatalf("RegisterType() error = %v, want nil", err)
	}
	stream := impl.WireStream{Nodes: []impl.WireNode{guardNode(true), guardNode(false)}}
	values, err := g.DecodeStream(stream)
	if err != nil {
		t.Fatalf("DecodeStream() error = %v, want nil", err)
	}
	if len(values) != 2 {
		t.Fatalf("DecodeStream() returned %d values, want 2", len(values))
	}
	for i, value := range values {
		if value.TypeID != "type-1" || value.TypeName != "record-one" {
			t.Fatalf("value %d identity = %+v, want type-1/record-one", i, value)
		}
		if len(value.Fields) != 2 || value.Fields[1].Text != "alpha" {
			t.Fatalf("value %d fields = %+v, want the two decoded fields", i, value.Fields)
		}
	}
	if stats := g.Stats(); stats.DecodedValues != 2 || stats.RejectedStreams != 0 {
		t.Fatalf("Stats() = %+v, want two decoded values", stats)
	}
}

func TestDecodeStreamRejectsUnknownType(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4})
	node := guardNode(false)
	node.TypeID = "type-ghost"
	values, err := g.DecodeStream(impl.WireStream{Nodes: []impl.WireNode{node}})
	if !errors.Is(err, impl.ErrUnknownType) {
		t.Fatalf("DecodeStream() error = %v, want ErrUnknownType", err)
	}
	if values != nil {
		t.Fatalf("DecodeStream() returned %d values on an unknown type, want nil", len(values))
	}
	if stats := g.Stats(); stats.DecodedValues != 0 || stats.RejectedStreams != 1 {
		t.Fatalf("Stats() = %+v, want one rejection and no decoded values", stats)
	}
}

func TestDecodeStreamRequiresFirstDefinition(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4})
	if err := g.RegisterType(guardDecl()); err != nil {
		t.Fatalf("RegisterType() error = %v, want nil", err)
	}
	values, err := g.DecodeStream(impl.WireStream{Nodes: []impl.WireNode{guardNode(false)}})
	if !errors.Is(err, impl.ErrMissingDefinition) {
		t.Fatalf("DecodeStream() error = %v, want ErrMissingDefinition", err)
	}
	if values != nil {
		t.Fatalf("DecodeStream() returned values without a definition, got %d", len(values))
	}
}

func TestDecodeStreamRejectsSignatureMismatch(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4})
	if err := g.RegisterType(guardDecl()); err != nil {
		t.Fatalf("RegisterType() error = %v, want nil", err)
	}
	node := guardNode(true)
	decl := guardDecl()
	decl.Fields = append(decl.Fields, impl.FieldSpec{Name: "extra", Kind: impl.KindBool})
	node.Decl = &decl
	values, err := g.DecodeStream(impl.WireStream{Nodes: []impl.WireNode{node}})
	if !errors.Is(err, impl.ErrSignatureMismatch) {
		t.Fatalf("DecodeStream() error = %v, want ErrSignatureMismatch", err)
	}
	if values != nil {
		t.Fatalf("DecodeStream() returned %d values on a signature mismatch, want nil", len(values))
	}
}

func TestDecodeStreamRejectsDuplicateDefinition(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4})
	if err := g.RegisterType(guardDecl()); err != nil {
		t.Fatalf("RegisterType() error = %v, want nil", err)
	}
	stream := impl.WireStream{Nodes: []impl.WireNode{guardNode(true), guardNode(true)}}
	values, err := g.DecodeStream(stream)
	if !errors.Is(err, impl.ErrDuplicateDefinition) {
		t.Fatalf("DecodeStream() error = %v, want ErrDuplicateDefinition", err)
	}
	if values != nil {
		t.Fatalf("DecodeStream() returned %d values on a repeated definition, want nil", len(values))
	}
}

func TestDecodeStreamRejectsValueShape(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4})
	if err := g.RegisterType(guardDecl()); err != nil {
		t.Fatalf("RegisterType() error = %v, want nil", err)
	}
	missing := guardNode(true)
	missing.Fields = missing.Fields[:1]
	if _, err := g.DecodeStream(impl.WireStream{Nodes: []impl.WireNode{missing}}); !errors.Is(err, impl.ErrValueShape) {
		t.Fatalf("short value error = %v, want ErrValueShape", err)
	}
	extra := guardNode(true)
	extra.Fields = append(extra.Fields, impl.FieldValue{Name: "z", Kind: impl.KindInt})
	if _, err := g.DecodeStream(impl.WireStream{Nodes: []impl.WireNode{extra}}); !errors.Is(err, impl.ErrValueShape) {
		t.Fatalf("long value error = %v, want ErrValueShape", err)
	}
}

func TestDecodeStreamRejectsTrailingBytes(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4})
	if err := g.RegisterType(guardDecl()); err != nil {
		t.Fatalf("RegisterType() error = %v, want nil", err)
	}
	stream := impl.WireStream{Nodes: []impl.WireNode{guardNode(true)}, Trailer: []byte{0x01}}
	values, err := g.DecodeStream(stream)
	if !errors.Is(err, impl.ErrTrailingBytes) {
		t.Fatalf("DecodeStream() error = %v, want ErrTrailingBytes", err)
	}
	if values != nil {
		t.Fatalf("DecodeStream() returned %d values with a non-empty trailer, want nil", len(values))
	}
}

func TestDecodeStreamHonorsValueBudget(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4, MaxValueBytes: 4})
	if err := g.RegisterType(guardDecl()); err != nil {
		t.Fatalf("RegisterType() error = %v, want nil", err)
	}
	node := guardNode(true)
	node.Fields[1].Text = "alpha"
	values, err := g.DecodeStream(impl.WireStream{Nodes: []impl.WireNode{node}})
	if !errors.Is(err, impl.ErrValueTooLarge) {
		t.Fatalf("DecodeStream() error = %v, want ErrValueTooLarge", err)
	}
	if values != nil {
		t.Fatalf("DecodeStream() returned %d values over the byte budget, want nil", len(values))
	}
}

func TestDecodeStreamIsAtomicOnFailure(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4, MaxValueBytes: 64})
	if err := g.RegisterType(guardDecl()); err != nil {
		t.Fatalf("RegisterType() error = %v, want nil", err)
	}
	bad := guardNode(false)
	bad.TypeID = "type-ghost"
	stream := impl.WireStream{Nodes: []impl.WireNode{guardNode(true), bad}}
	values, err := g.DecodeStream(stream)
	if !errors.Is(err, impl.ErrUnknownType) {
		t.Fatalf("DecodeStream() error = %v, want ErrUnknownType", err)
	}
	if values != nil {
		t.Fatalf("DecodeStream() leaked %d decoded values on a failed stream", len(values))
	}
	stats := g.Stats()
	if stats.DecodedValues != 0 || stats.RejectedStreams != 1 {
		t.Fatalf("Stats() = %+v, want no decoded values and exactly one rejected stream", stats)
	}
	if stats.RegisteredTypes != 1 {
		t.Fatalf("registered types = %d, want the registry left intact", stats.RegisteredTypes)
	}
}

func TestSnapshotRestoreAndDecodeNode(t *testing.T) {
	g := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4, MaxValueBytes: 64})
	decl := guardDecl()
	if err := g.RegisterType(decl); err != nil {
		t.Fatalf("RegisterType() error = %v, want nil", err)
	}
	value, err := g.DecodeNode(guardNode(true))
	if err != nil {
		t.Fatalf("DecodeNode() error = %v, want nil", err)
	}
	if value.TypeID != "type-1" || len(value.Fields) != 2 {
		t.Fatalf("DecodeNode() = %+v, want the decoded record", value)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v, want nil", err)
	}
	restored := impl.NewGobTypeRegistryGuard(impl.GuardConfig{MaxTypes: 4, MaxValueBytes: 64})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v, want nil", err)
	}
	found, ok := restored.LookupType(decl.TypeID)
	if !ok || !reflect.DeepEqual(found, decl) {
		t.Fatalf("restored LookupType() = %+v/%v, want %+v", found, ok, decl)
	}
	if again, err := restored.DecodeNode(guardNode(true)); err != nil || len(again.Fields) != 2 {
		t.Fatalf("DecodeNode() after restore = %+v/%v, want the decoded record", again, err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.TypeCount(); got != 1 {
		t.Fatalf("TypeCount() after a bad restore = %d, want 1", got)
	}
}
