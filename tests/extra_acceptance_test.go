package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-17"
)

func TestExtraAcceptanceEdges(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	key := testAccessKey()
	key.Services = []string{"storage"}
	if err := b.RegisterKey(key); err != nil {
		t.Fatal(err)
	}
	body := []byte("payload")

	swapped := scopeRequest(key.KeyID, body)
	swapped.Service = "compute"
	if _, err := b.Verify(swapped); !errors.Is(err, impl.ErrServiceOutOfScope) {
		t.Fatalf("same-region service swap = %v", err)
	}

	tampered := scopeRequest(key.KeyID, body)
	tampered.Body = []byte("other")
	if _, err := b.Verify(tampered); !errors.Is(err, impl.ErrPayloadDigestMismatch) {
		t.Fatalf("payload swap = %v", err)
	}

	cased := scopeRequest(key.KeyID, body)
	cased.SignedHeaders = []string{"HOST", "Host", "X-AMZ-DATE"}
	cased.Headers = []impl.Header{{Name: "HOST", Value: "api.example"}, {Name: "host", Value: "api.example"}, {Name: "x-amz-date", Value: "20260914T100000Z"}}
	if _, err := b.Verify(cased); err != nil {
		t.Fatalf("case/duplicate header normalization = %v", err)
	}

	emptyDuplicates := scopeRequest(key.KeyID, body)
	emptyDuplicates.Headers = []impl.Header{{Name: "host", Value: " "}, {Name: "HOST", Value: "\t"}}
	if _, err := b.Verify(emptyDuplicates); !errors.Is(err, impl.ErrSignedHeadersMismatch) {
		t.Fatalf("all-empty duplicate header = %v", err)
	}

	badDate := scopeRequest(key.KeyID, body)
	badDate.Date = badDate.Date.Add(90 * time.Second)
	badDate.ScopeDate = "20260913"
	if _, err := b.Verify(badDate); !errors.Is(err, impl.ErrScopeDateMismatch) {
		t.Fatalf("scope date = %v", err)
	}

	upperDigest := scopeRequest(key.KeyID, body)
	upperDigest.PayloadDigest = "E3B0C44298FC1C149AFBF4C8996FB92427AE41E4649B934CA495991B7852B855"
	if _, err := b.Verify(upperDigest); !errors.Is(err, impl.ErrPayloadDigestMismatch) {
		t.Fatalf("uppercase digest = %v", err)
	}

	token := impl.SessionToken{TokenID: "tok-inherit", KeyID: key.KeyID, NotAfter: key.NotAfter}
	if err := b.RegisterToken(token); err != nil {
		t.Fatal(err)
	}
	inherited := scopeRequest(key.KeyID, body)
	inherited.TokenID = token.TokenID
	if _, err := b.Verify(inherited); err != nil {
		t.Fatalf("inherited token = %v", err)
	}

	const workers = 32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Verify(scopeRequest(key.KeyID, body)); err != nil {
				t.Errorf("concurrent accept = %v", err)
			}
		}()
	}
	wg.Wait()
	if got, want := b.Stats().Accepted, 2+workers; got != want {
		t.Fatalf("accepted = %d, want %d", got, want)
	}

	data, err := b.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fresh := newScopeBinder(5 * time.Minute)
	emptyData, err := fresh.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Restore(emptyData); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.LookupKey(key.KeyID); ok {
		t.Fatal("empty restore kept key")
	}
	if b.Stats() != (impl.ScopeStats{}) {
		t.Fatalf("empty restore stats = %+v", b.Stats())
	}
	if err := b.Restore(data); err != nil {
		t.Fatal(err)
	}
	_ = fresh

	before := b.Stats()
	if err := b.Restore([]byte(fmt.Sprintf("{\"version\":1,\"keys\":[],\"tokens\":[],\"stats\":%d}", -1))); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("negative stats restore = %v", err)
	}
	if b.Stats() != before {
		t.Fatalf("bad restore changed stats: %+v != %+v", b.Stats(), before)
	}
}
