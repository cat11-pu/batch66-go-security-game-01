package task

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"

	impl "gsb/batch66-go-safety-net-08"
)

func newBinding() *impl.DohMessageBinding {
	return impl.NewDohMessageBinding(impl.BindingConfig{
		MaxBodyBytes:    512,
		MaxMessageBytes: 512,
	})
}

func registerEndpoints(t *testing.T, b *impl.DohMessageBinding) {
	t.Helper()
	for _, method := range []string{"GET", "POST"} {
		if err := b.RegisterEndpoint("/dns-query", method, impl.MediaTypeDNSMessage); err != nil {
			t.Fatalf("RegisterEndpoint(%s) failed: %v", method, err)
		}
	}
}

func wireQuery(id uint16, name string, qtype uint16) []byte {
	msg := make([]byte, 12, 64)
	binary.BigEndian.PutUint16(msg[0:2], id)
	binary.BigEndian.PutUint16(msg[2:4], 0x0100)
	binary.BigEndian.PutUint16(msg[4:6], 1)
	for _, label := range strings.Split(name, ".") {
		msg = append(msg, byte(len(label)))
		msg = append(msg, label...)
	}
	msg = append(msg, 0)
	msg = binary.BigEndian.AppendUint16(msg, qtype)
	msg = binary.BigEndian.AppendUint16(msg, 1)
	return msg
}

func getRequest(id uint16, name string, qtype uint16) impl.Request {
	param := base64.RawURLEncoding.EncodeToString(wireQuery(id, name, qtype))
	return impl.Request{
		Method:    "GET",
		Path:      "/dns-query",
		MediaType: impl.MediaTypeDNSMessage,
		Query:     "dns=" + url.QueryEscape(param),
		MessageID: id,
	}
}

func TestRegisterEndpointValidates(t *testing.T) {
	b := newBinding()
	if err := b.RegisterEndpoint("dns-query", "GET", impl.MediaTypeDNSMessage); !errors.Is(err, impl.ErrInvalidEndpoint) {
		t.Fatalf("path without slash error = %v, want ErrInvalidEndpoint", err)
	}
	if err := b.RegisterEndpoint("/dns-query", "PUT", impl.MediaTypeDNSMessage); !errors.Is(err, impl.ErrInvalidEndpoint) {
		t.Fatalf("unsupported method error = %v, want ErrInvalidEndpoint", err)
	}
	if err := b.RegisterEndpoint("/dns-query", "GET", "application/json"); !errors.Is(err, impl.ErrInvalidEndpoint) {
		t.Fatalf("unsupported media type error = %v, want ErrInvalidEndpoint", err)
	}
	registerEndpoints(t, b)
	if err := b.RegisterEndpoint("/dns-query", "GET", impl.MediaTypeDNSMessage); !errors.Is(err, impl.ErrEndpointExists) {
		t.Fatalf("duplicate endpoint error = %v, want ErrEndpointExists", err)
	}
	if stats := b.Stats(); stats.Endpoints != 2 {
		t.Fatalf("endpoint count = %d, want 2", stats.Endpoints)
	}
}

func TestBindRejectsUnknownEndpoint(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	req := getRequest(1, "example.test", 1)
	req.Path = "/other"
	if _, err := b.Bind(req); !errors.Is(err, impl.ErrEndpointNotFound) {
		t.Fatalf("unknown path error = %v, want ErrEndpointNotFound", err)
	}
	req = getRequest(1, "example.test", 1)
	req.Method = "PUT"
	if _, err := b.Bind(req); !errors.Is(err, impl.ErrMethodDenied) {
		t.Fatalf("unknown method error = %v, want ErrMethodDenied", err)
	}
	req = getRequest(1, "example.test", 1)
	req.MediaType = "application/json"
	if _, err := b.Bind(req); !errors.Is(err, impl.ErrMediaType) {
		t.Fatalf("wrong media type error = %v, want ErrMediaType", err)
	}
}

func TestBindGetDecodesRawBase64URL(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	wire := wireQuery(7, "example.test", 1)
	param := base64.RawURLEncoding.EncodeToString(wire)
	decoded, err := b.DecodeGetParam(param)
	if err != nil {
		t.Fatalf("DecodeGetParam failed: %v", err)
	}
	if !bytes.Equal(decoded, wire) {
		t.Fatalf("decoded message = %x, want %x", decoded, wire)
	}
	bound, err := b.Bind(getRequest(7, "example.test", 1))
	if err != nil {
		t.Fatalf("Get bind failed: %v", err)
	}
	if bound.MessageID != 7 || bound.Question != "example.test" || bound.Type != 1 {
		t.Fatalf("bound request = %+v, want id 7 question example.test type 1", bound)
	}
	if bound.Method != "GET" || bound.CacheKey == "" {
		t.Fatalf("bound method/key = %q/%q, want GET and a cache key", bound.Method, bound.CacheKey)
	}
}

func TestBindGetRejectsInvalidParam(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	req := getRequest(7, "example.test", 1)
	req.Query = ""
	if _, err := b.Bind(req); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("missing dns parameter error = %v, want ErrInvalidQuery", err)
	}
	req.Query = "dns=!!!"
	if _, err := b.Bind(req); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("bad base64 error = %v, want ErrInvalidQuery", err)
	}
	first := base64.RawURLEncoding.EncodeToString(wireQuery(7, "example.test", 1))
	second := base64.RawURLEncoding.EncodeToString(wireQuery(7, "other.test", 1))
	req.Query = "dns=" + first + "&dns=" + second
	if _, err := b.Bind(req); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("repeated dns parameter error = %v, want ErrInvalidQuery", err)
	}
}

func TestBindGetRejectsIDMismatch(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	req := getRequest(7, "example.test", 1)
	req.MessageID = 8
	if _, err := b.Bind(req); !errors.Is(err, impl.ErrIDMismatch) {
		t.Fatalf("id mismatch error = %v, want ErrIDMismatch", err)
	}
	if stats := b.Stats(); stats.Cached != 0 || stats.Bound != 0 {
		t.Fatalf("stats after id mismatch = %+v, want nothing cached", stats)
	}
}

func TestBindPostValidatesBody(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	req := impl.Request{
		Method:    "POST",
		Path:      "/dns-query",
		MediaType: impl.MediaTypeDNSMessage,
		MessageID: 7,
	}
	if _, err := b.Bind(req); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("empty body error = %v, want ErrInvalidQuery", err)
	}
	req.Body = make([]byte, 600)
	if _, err := b.Bind(req); !errors.Is(err, impl.ErrBodyTooLarge) {
		t.Fatalf("oversized body error = %v, want ErrBodyTooLarge", err)
	}
	req.Body = wireQuery(7, "example.test", 28)
	bound, err := b.Bind(req)
	if err != nil {
		t.Fatalf("post bind failed: %v", err)
	}
	if bound.Question != "example.test" || bound.Type != 28 || bound.Method != "POST" {
		t.Fatalf("bound post = %+v, want example.test type 28 over POST", bound)
	}
}

func TestBindRejectsBodyOrQueryMismatch(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	get := getRequest(7, "example.test", 1)
	get.Body = wireQuery(7, "example.test", 1)
	if _, err := b.Bind(get); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("GET with body error = %v, want ErrInvalidQuery", err)
	}
	post := impl.Request{
		Method:    "POST",
		Path:      "/dns-query",
		MediaType: impl.MediaTypeDNSMessage,
		Query:     "dns=abc",
		Body:      wireQuery(7, "example.test", 1),
		MessageID: 7,
	}
	if _, err := b.Bind(post); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("POST with query error = %v, want ErrInvalidQuery", err)
	}
}

func TestBindRecordsMessageIdentityAndStats(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	bound, err := b.Bind(getRequest(7, "example.test", 1))
	if err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	if bound.Path != "/dns-query" || bound.MediaType != impl.MediaTypeDNSMessage {
		t.Fatalf("bound endpoint = %+v, want the registered endpoint", bound)
	}
	stats := b.Stats()
	if stats.Endpoints != 2 || stats.Bound != 1 || stats.Cached != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want two endpoints, one bound and one cached", stats)
	}
}

func TestCacheKeyStableAndDistinct(t *testing.T) {
	b := newBinding()
	req := getRequest(7, "example.test", 1)
	first, err := b.CacheKeyFor(req)
	if err != nil {
		t.Fatalf("CacheKeyFor failed: %v", err)
	}
	second, err := b.CacheKeyFor(req)
	if err != nil {
		t.Fatalf("second CacheKeyFor failed: %v", err)
	}
	if first == "" || first != second {
		t.Fatalf("cache keys = %q/%q, want one stable non-empty key", first, second)
	}
	otherID, err := b.CacheKeyFor(getRequest(8, "example.test", 1))
	if err != nil {
		t.Fatalf("other id key failed: %v", err)
	}
	if otherID == first {
		t.Fatal("different message ids produced the same cache key")
	}
	otherName, err := b.CacheKeyFor(getRequest(7, "other.test", 1))
	if err != nil {
		t.Fatalf("other name key failed: %v", err)
	}
	if otherName == first {
		t.Fatal("different questions produced the same cache key")
	}
	registerEndpoints(t, b)
	bound, err := b.Bind(req)
	if err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	if bound.CacheKey != first {
		t.Fatalf("bound cache key = %q, want %q", bound.CacheKey, first)
	}
}

func TestBindRejectsProvidedCacheKeyMismatch(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	req := getRequest(7, "example.test", 1)
	req.CacheKey = "provided-by-client"
	if _, err := b.Bind(req); !errors.Is(err, impl.ErrCacheKeyMismatch) {
		t.Fatalf("cache key mismatch error = %v, want ErrCacheKeyMismatch", err)
	}
	if _, ok := b.Lookup("provided-by-client"); ok {
		t.Fatal("mismatched cache key was recorded")
	}
	if stats := b.Stats(); stats.Rejected != 1 || stats.Bound != 0 {
		t.Fatalf("stats after cache mismatch = %+v, want one rejection", stats)
	}
}

func TestLookupReturnsCachedBinding(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	bound, err := b.Bind(getRequest(7, "example.test", 1))
	if err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	got, ok := b.Lookup(bound.CacheKey)
	if !ok || got != bound {
		t.Fatalf("Lookup = %+v/%v, want %+v", got, ok, bound)
	}
	if _, ok := b.Lookup("missing-key"); ok {
		t.Fatal("Lookup reported an unknown cache key")
	}
}

func TestVerifyResponseAcceptsMatching(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	bound, err := b.Bind(getRequest(7, "example.test", 1))
	if err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	resp := impl.Response{
		Status:          200,
		ContentType:     impl.MediaTypeDNSMessage,
		ContentEncoding: "identity",
		Body:            wireQuery(7, "example.test", 1),
	}
	if err := b.VerifyResponse(bound, resp); err != nil {
		t.Fatalf("identity response rejected: %v", err)
	}
	resp.ContentEncoding = ""
	if err := b.VerifyResponse(bound, resp); err != nil {
		t.Fatalf("response with empty encoding rejected: %v", err)
	}
}

func TestVerifyResponseRejectsRedirect(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	bound, err := b.Bind(getRequest(7, "example.test", 1))
	if err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	resp := impl.Response{
		Status:          302,
		Location:        "/other-endpoint",
		ContentType:     impl.MediaTypeDNSMessage,
		ContentEncoding: "identity",
		Body:            wireQuery(7, "example.test", 1),
	}
	if err := b.VerifyResponse(bound, resp); !errors.Is(err, impl.ErrRedirectDenied) {
		t.Fatalf("redirect error = %v, want ErrRedirectDenied", err)
	}
	resp.Status = 301
	if err := b.VerifyResponse(bound, resp); !errors.Is(err, impl.ErrRedirectDenied) {
		t.Fatalf("permanent redirect error = %v, want ErrRedirectDenied", err)
	}
}

func TestVerifyResponseRejectsMismatch(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	bound, err := b.Bind(getRequest(7, "example.test", 1))
	if err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	base := impl.Response{
		Status:          200,
		ContentType:     impl.MediaTypeDNSMessage,
		ContentEncoding: "identity",
		Body:            wireQuery(7, "example.test", 1),
	}
	badStatus := base
	badStatus.Status = 500
	if err := b.VerifyResponse(bound, badStatus); !errors.Is(err, impl.ErrUnexpectedStatus) {
		t.Fatalf("bad status error = %v, want ErrUnexpectedStatus", err)
	}
	badType := base
	badType.ContentType = "application/json"
	if err := b.VerifyResponse(bound, badType); !errors.Is(err, impl.ErrMediaType) {
		t.Fatalf("bad content type error = %v, want ErrMediaType", err)
	}
	badID := base
	badID.Body = wireQuery(8, "example.test", 1)
	if err := b.VerifyResponse(bound, badID); !errors.Is(err, impl.ErrIDMismatch) {
		t.Fatalf("bad response id error = %v, want ErrIDMismatch", err)
	}
	badQuestion := base
	badQuestion.Body = wireQuery(7, "other.test", 1)
	if err := b.VerifyResponse(bound, badQuestion); !errors.Is(err, impl.ErrQuestionMismatch) {
		t.Fatalf("bad question error = %v, want ErrQuestionMismatch", err)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	b := newBinding()
	registerEndpoints(t, b)
	bound, err := b.Bind(getRequest(7, "example.test", 1))
	if err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBinding()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Stats(), b.Stats()) {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), b.Stats())
	}
	got, ok := restored.Lookup(bound.CacheKey)
	if !ok || got != bound {
		t.Fatalf("restored lookup = %+v/%v, want %+v", got, ok, bound)
	}
	again, err := restored.Bind(getRequest(7, "example.test", 1))
	if err != nil {
		t.Fatalf("bind after restore failed: %v", err)
	}
	if again.CacheKey != bound.CacheKey {
		t.Fatalf("cache key after restore = %q, want %q", again.CacheKey, bound.CacheKey)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Lookup(bound.CacheKey); !ok {
		t.Fatal("bad restore dropped the recorded binding")
	}
}
