package task

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering services and while carrying one
// authenticator through subkey registration, confirmation and application
// data exchange.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrServiceExists        = errors.New("service already registered")
	ErrServiceNotFound      = errors.New("service not registered")
	ErrExchangeNotFound     = errors.New("exchange not found")
	ErrExchangeBudget       = errors.New("exchange budget exhausted")
	ErrStaleAuthenticator   = errors.New("authenticator outside replay window")
	ErrReplay               = errors.New("authenticator timestamp already consumed")
	ErrSubkeyMissing        = errors.New("authenticator carries no subkey")
	ErrStateViolation       = errors.New("exchange state does not allow this operation")
	ErrConfirmationMissing  = errors.New("confirmation proof missing")
	ErrConfirmationMismatch = errors.New("confirmation proof mismatch")
	ErrNotReady             = errors.New("channel is not confirmed")
	ErrIntegrity            = errors.New("application data integrity check failed")
	ErrSequenceReplay       = errors.New("application sequence already consumed")
	ErrBadSnapshot          = errors.New("malformed exchange snapshot")
)

// ApConfig carries the replay window and the bound on exchanges that have not
// been disconnected. A non-positive MaxExchanges means no bound.
type ApConfig struct {
	ReplayWindow time.Duration
	MaxExchanges int
}

// ApState describes how far one AP exchange has progressed.
type ApState int

const (
	// ApReceived means the service credential was accepted.
	ApReceived ApState = iota + 1
	// ApAuthenticatorVerified means the authenticator timestamp and nonce were
	// accepted.
	ApAuthenticatorVerified
	// ApSubkeyRegistered means the authenticator subkey is bound to the
	// exchange.
	ApSubkeyRegistered
	// ApConfirmationIssued means the confirmation proof was produced.
	ApConfirmationIssued
	// ApChannelReady means both directions confirmed the subkey and application
	// data may flow.
	ApChannelReady
	// ApDisconnected means the exchange is terminal.
	ApDisconnected
)

// Authenticator is the initiator half of an AP exchange. Subkey is optional on
// the wire; an AP exchange without one cannot reach the ready state here.
type Authenticator struct {
	ClientID  string
	ServiceID string
	Timestamp time.Time
	Nonce     []byte
	Subkey    []byte
}

// ApExchange is the server-visible record of one AP exchange.
type ApExchange struct {
	ExchangeID string
	ClientID   string
	ServiceID  string
	Timestamp  time.Time
	State      ApState
	Confirmed  bool
	CreatedAt  time.Time
}

// ApRep is the confirmation produced for one exchange. Confirmation must be
// recomputed with the registered subkey.
type ApRep struct {
	ExchangeID   string
	Timestamp    time.Time
	Nonce        []byte
	Confirmation []byte
}

// ApStats reports registry and message counters.
type ApStats struct {
	Services       int
	Exchanges      int
	Ready          int
	Disconnected   int
	Replays        int
	SealedMessages int
	OpenedMessages int
}

type replayKey struct {
	ClientID  string
	ServiceID string
	Timestamp int64
}

type exchangeRecord struct {
	id               string
	clientID         string
	serviceID        string
	timestamp        time.Time
	nonce            []byte
	subkey           []byte
	state            ApState
	confirmed        bool
	createdAt        time.Time
	confirmation     []byte
	sentSequence     uint64
	receivedSequence uint64
}

// ApSubkeyConfirmation owns registered service keys, the authenticator replay
// window and the subkey confirmation state of every exchange.
type ApSubkeyConfirmation struct {
	cfg ApConfig

	mu             sync.Mutex
	now            time.Time
	services       map[string][]byte
	consumed       map[replayKey]struct{}
	exchanges      map[string]*exchangeRecord
	nextExchangeID uint64
	replays        int
	sealedMessages int
	openedMessages int
}

// NewApSubkeyConfirmation builds an empty confirmation registry.
func NewApSubkeyConfirmation(cfg ApConfig) *ApSubkeyConfirmation {
	return &ApSubkeyConfirmation{
		cfg:       cfg,
		now:       time.Now(),
		services:  make(map[string][]byte),
		consumed:  make(map[replayKey]struct{}),
		exchanges: make(map[string]*exchangeRecord),
	}
}

// Config returns the limits the registry was built with.
func (a *ApSubkeyConfirmation) Config() ApConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetNow moves the module clock used for replay window checks.
func (a *ApSubkeyConfirmation) SetNow(now time.Time) {
	a.mu.Lock()
	a.now = now
	a.mu.Unlock()
}

// RegisterService binds one service identifier to its session key.
func (a *ApSubkeyConfirmation) RegisterService(serviceID string, sessionKey []byte) error {
	if strings.TrimSpace(serviceID) == "" || len(sessionKey) == 0 {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.services[serviceID]; exists {
		return ErrServiceExists
	}
	a.services[serviceID] = append([]byte(nil), sessionKey...)
	return nil
}

// BeginExchange consumes one authenticator timestamp and registers the subkey
// carried by the authenticator.
func (a *ApSubkeyConfirmation) BeginExchange(auth Authenticator) (ApExchange, error) {
	if strings.TrimSpace(auth.ClientID) == "" ||
		strings.TrimSpace(auth.ServiceID) == "" ||
		auth.Timestamp.IsZero() {
		return ApExchange{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.services[auth.ServiceID]; !ok {
		return ApExchange{}, ErrServiceNotFound
	}
	if len(auth.Subkey) == 0 {
		return ApExchange{}, ErrSubkeyMissing
	}

	key := replayKey{
		ClientID:  auth.ClientID,
		ServiceID: auth.ServiceID,
		Timestamp: auth.Timestamp.UnixNano(),
	}
	if _, consumed := a.consumed[key]; consumed {
		a.replays++
		return ApExchange{}, ErrReplay
	}
	if !a.timestampInWindow(auth.Timestamp) {
		return ApExchange{}, ErrStaleAuthenticator
	}
	if a.cfg.MaxExchanges > 0 && a.activeExchanges() >= a.cfg.MaxExchanges {
		return ApExchange{}, ErrExchangeBudget
	}

	id := a.allocateExchangeID()
	now := a.now
	rec := &exchangeRecord{
		id:           id,
		clientID:     auth.ClientID,
		serviceID:    auth.ServiceID,
		timestamp:    auth.Timestamp,
		nonce:        append([]byte(nil), auth.Nonce...),
		subkey:       append([]byte(nil), auth.Subkey...),
		state:        ApSubkeyRegistered,
		createdAt:    now,
		confirmation: nil,
	}
	a.exchanges[id] = rec
	a.consumed[key] = struct{}{}
	return exchangeView(rec), nil
}

// IssueConfirmation produces the confirmation proof with the registered subkey
// of one exchange.
func (a *ApSubkeyConfirmation) IssueConfirmation(exchangeID string) (ApRep, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.exchanges[exchangeID]
	if !ok {
		return ApRep{}, ErrExchangeNotFound
	}
	switch rec.state {
	case ApSubkeyRegistered, ApConfirmationIssued, ApChannelReady:
	default:
		return ApRep{}, ErrStateViolation
	}

	if len(rec.confirmation) == 0 {
		rec.confirmation = confirmationProof(rec.subkey, rec)
	}
	if rec.state == ApSubkeyRegistered {
		rec.state = ApConfirmationIssued
	}
	return confirmationView(rec), nil
}

// AcceptConfirmation verifies the initiator side confirmation and moves the
// exchange to the ready state on success. A missing or mismatched proof
// disconnects the exchange.
func (a *ApSubkeyConfirmation) AcceptConfirmation(exchangeID string, rep ApRep) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.exchanges[exchangeID]
	if !ok {
		return ErrExchangeNotFound
	}
	if rec.state == ApDisconnected {
		return ErrStateViolation
	}
	if len(rep.Confirmation) == 0 {
		a.disconnectLocked(rec)
		return ErrConfirmationMissing
	}

	expected := confirmationProof(rec.subkey, rec)
	fieldsMatch := rep.ExchangeID == rec.id &&
		rep.Timestamp.Equal(rec.timestamp) &&
		hmac.Equal(rep.Nonce, rec.nonce)
	if !fieldsMatch || !hmac.Equal(rep.Confirmation, expected) {
		a.disconnectLocked(rec)
		return ErrConfirmationMismatch
	}

	rec.confirmed = true
	rec.state = ApChannelReady
	if len(rec.confirmation) == 0 {
		rec.confirmation = append([]byte(nil), rep.Confirmation...)
	}
	return nil
}

// Disconnect terminates one exchange. Repeated disconnects are accepted.
func (a *ApSubkeyConfirmation) Disconnect(exchangeID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.exchanges[exchangeID]
	if !ok {
		return ErrExchangeNotFound
	}
	a.disconnectLocked(rec)
	return nil
}

// Exchange returns a copy of one exchange record.
func (a *ApSubkeyConfirmation) Exchange(exchangeID string) (ApExchange, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.exchanges[exchangeID]
	if !ok {
		return ApExchange{}, false
	}
	return exchangeView(rec), true
}

// SealApplicationData protects one application payload with the exchange
// subkey and a strictly increasing sequence number.
func (a *ApSubkeyConfirmation) SealApplicationData(exchangeID string, payload []byte) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.exchanges[exchangeID]
	if !ok {
		return nil, ErrExchangeNotFound
	}
	if rec.state != ApChannelReady {
		return nil, ErrNotReady
	}
	if rec.sentSequence == ^uint64(0) {
		return nil, ErrStateViolation
	}

	sequence := rec.sentSequence + 1
	aead, err := applicationAEAD(rec.subkey)
	if err != nil {
		return nil, err
	}
	header := applicationHeader(sequence)
	nonce := applicationNonce(rec, sequence)
	aad := applicationAAD(header, rec.id)
	sealed := aead.Seal(nil, nonce, payload, aad)

	out := make([]byte, 0, len(header)+len(nonce)+len(sealed))
	out = append(out, header...)
	out = append(out, nonce...)
	out = append(out, sealed...)
	rec.sentSequence = sequence
	a.sealedMessages++
	return out, nil
}

// OpenApplicationData verifies and unwraps one sealed application payload.
func (a *ApSubkeyConfirmation) OpenApplicationData(exchangeID string, sealed []byte) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.exchanges[exchangeID]
	if !ok {
		return nil, ErrExchangeNotFound
	}
	if rec.state != ApChannelReady {
		if rec.state == ApConfirmationIssued {
			a.disconnectLocked(rec)
		}
		return nil, ErrNotReady
	}
	if len(sealed) < applicationHeaderSize+applicationNonceSize+16 {
		return nil, ErrIntegrity
	}
	header := sealed[:applicationHeaderSize]
	if !bytes.Equal(header[:len(applicationMagic)], []byte(applicationMagic)) {
		return nil, ErrIntegrity
	}
	sequence := binary.BigEndian.Uint64(header[len(applicationMagic):])
	nonce := sealed[applicationHeaderSize : applicationHeaderSize+applicationNonceSize]
	ciphertext := sealed[applicationHeaderSize+applicationNonceSize:]

	aead, err := applicationAEAD(rec.subkey)
	if err != nil {
		return nil, err
	}
	payload, err := aead.Open(nil, nonce, ciphertext, applicationAAD(header, rec.id))
	if err != nil {
		return nil, ErrIntegrity
	}
	if sequence <= rec.receivedSequence {
		a.replays++
		return nil, ErrSequenceReplay
	}

	rec.receivedSequence = sequence
	a.openedMessages++
	return payload, nil
}

// Stats reports services, exchanges and message counters.
func (a *ApSubkeyConfirmation) Stats() ApStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := ApStats{
		Services:       len(a.services),
		Exchanges:      len(a.exchanges),
		Replays:        a.replays,
		SealedMessages: a.sealedMessages,
		OpenedMessages: a.openedMessages,
	}
	for _, rec := range a.exchanges {
		switch rec.state {
		case ApChannelReady:
			stats.Ready++
		case ApDisconnected:
			stats.Disconnected++
		}
	}
	return stats
}

func (a *ApSubkeyConfirmation) timestampInWindow(ts time.Time) bool {
	if a.cfg.ReplayWindow <= 0 {
		return ts.Equal(a.now)
	}
	delta := a.now.Sub(ts)
	if delta < 0 {
		delta = -delta
	}
	return delta <= a.cfg.ReplayWindow
}

func (a *ApSubkeyConfirmation) activeExchanges() int {
	count := 0
	for _, rec := range a.exchanges {
		if rec.state != ApDisconnected {
			count++
		}
	}
	return count
}

func (a *ApSubkeyConfirmation) allocateExchangeID() string {
	for {
		a.nextExchangeID++
		id := "ap-" + strconv.FormatUint(a.nextExchangeID, 10)
		if _, exists := a.exchanges[id]; !exists {
			return id
		}
	}
}

func (a *ApSubkeyConfirmation) disconnectLocked(rec *exchangeRecord) {
	rec.state = ApDisconnected
	rec.confirmed = false
}

func exchangeView(rec *exchangeRecord) ApExchange {
	return ApExchange{
		ExchangeID: rec.id,
		ClientID:   rec.clientID,
		ServiceID:  rec.serviceID,
		Timestamp:  rec.timestamp,
		State:      rec.state,
		Confirmed:  rec.confirmed,
		CreatedAt:  rec.createdAt,
	}
}

func confirmationView(rec *exchangeRecord) ApRep {
	return ApRep{
		ExchangeID:   rec.id,
		Timestamp:    rec.timestamp,
		Nonce:        append([]byte(nil), rec.nonce...),
		Confirmation: append([]byte(nil), rec.confirmation...),
	}
}

func confirmationProof(subkey []byte, rec *exchangeRecord) []byte {
	challenge := sha256.New()
	io.WriteString(challenge, "gsb/ap-confirmation-challenge/v1\x00")
	writeConfirmationField(challenge, rec.id)
	writeConfirmationField(challenge, rec.clientID)
	writeConfirmationField(challenge, rec.serviceID)
	writeConfirmationField(challenge, rec.timestamp.UTC().Format(time.RFC3339Nano))
	writeConfirmationField(challenge, string(rec.nonce))
	challengeSum := challenge.Sum(nil)

	mac := hmac.New(sha256.New, subkey)
	io.WriteString(mac, "gsb/ap-confirmation-proof/v1\x00")
	mac.Write(challengeSum)
	return mac.Sum(nil)
}

func writeConfirmationField(w io.Writer, value string) {
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(value)))
	_, _ = w.Write(size[:])
	_, _ = io.WriteString(w, value)
}

const (
	applicationMagic      = "GSBAPv1\x00"
	applicationHeaderSize = len(applicationMagic) + 8
	applicationNonceSize  = 12
	applicationAADDomain  = "gsb/ap-application/v1\x00"
)

func applicationAEAD(subkey []byte) (cipher.AEAD, error) {
	mac := hmac.New(sha256.New, subkey)
	io.WriteString(mac, "gsb/ap-application-key/v1")
	key := mac.Sum(nil)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func applicationHeader(sequence uint64) []byte {
	header := make([]byte, applicationHeaderSize)
	copy(header, applicationMagic)
	binary.BigEndian.PutUint64(header[len(applicationMagic):], sequence)
	return header
}

func applicationNonce(rec *exchangeRecord, sequence uint64) []byte {
	mac := hmac.New(sha256.New, rec.subkey)
	io.WriteString(mac, "gsb/ap-application-nonce/v1\x00")
	writeConfirmationField(mac, rec.id)
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], sequence)
	mac.Write(encoded[:])
	return mac.Sum(nil)[:applicationNonceSize]
}

func applicationAAD(header []byte, exchangeID string) []byte {
	aad := make([]byte, 0, len(applicationAADDomain)+len(header)+8+len(exchangeID))
	aad = append(aad, applicationAADDomain...)
	aad = append(aad, header...)
	aad = append(aad, make([]byte, 8)...)
	binary.BigEndian.PutUint64(aad[len(aad)-8:], uint64(len(exchangeID)))
	aad = append(aad, exchangeID...)
	return aad
}

const (
	snapshotFormat  = "gsb/ap-subkey-confirmation/v1"
	snapshotVersion = 1
)

type snapshotConfig struct {
	ReplayWindow time.Duration `json:"replay_window"`
	MaxExchanges int           `json:"max_exchanges"`
}

type snapshotService struct {
	ServiceID  string `json:"service_id"`
	SessionKey []byte `json:"session_key"`
}

type snapshotConsumed struct {
	ClientID  string `json:"client_id"`
	ServiceID string `json:"service_id"`
	Timestamp int64  `json:"timestamp"`
}

type snapshotExchange struct {
	ExchangeID       string    `json:"exchange_id"`
	ClientID         string    `json:"client_id"`
	ServiceID        string    `json:"service_id"`
	Timestamp        time.Time `json:"timestamp"`
	Nonce            []byte    `json:"nonce"`
	Subkey           []byte    `json:"subkey"`
	State            ApState   `json:"state"`
	Confirmed        bool      `json:"confirmed"`
	CreatedAt        time.Time `json:"created_at"`
	Confirmation     []byte    `json:"confirmation,omitempty"`
	SentSequence     uint64    `json:"sent_sequence"`
	ReceivedSequence uint64    `json:"received_sequence"`
}

type snapshotPayload struct {
	Config         snapshotConfig     `json:"config"`
	Now            time.Time          `json:"now"`
	Services       []snapshotService  `json:"services"`
	Consumed       []snapshotConsumed `json:"consumed"`
	Exchanges      []snapshotExchange `json:"exchanges"`
	NextExchangeID uint64             `json:"next_exchange_id"`
	Replays        int                `json:"replays"`
	SealedMessages int                `json:"sealed_messages"`
	OpenedMessages int                `json:"opened_messages"`
}

type snapshotEnvelope struct {
	Format  string          `json:"format"`
	Version int             `json:"version"`
	Digest  string          `json:"digest"`
	Payload json.RawMessage `json:"payload"`
}

// Snapshot exports services, consumed timestamps, exchanges and sequence
// counters.
func (a *ApSubkeyConfirmation) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := snapshotPayload{
		Config: snapshotConfig{
			ReplayWindow: a.cfg.ReplayWindow,
			MaxExchanges: a.cfg.MaxExchanges,
		},
		Now:            a.now,
		Services:       make([]snapshotService, 0, len(a.services)),
		Consumed:       make([]snapshotConsumed, 0, len(a.consumed)),
		Exchanges:      make([]snapshotExchange, 0, len(a.exchanges)),
		NextExchangeID: a.nextExchangeID,
		Replays:        a.replays,
		SealedMessages: a.sealedMessages,
		OpenedMessages: a.openedMessages,
	}

	for serviceID, key := range a.services {
		payload.Services = append(payload.Services, snapshotService{
			ServiceID:  serviceID,
			SessionKey: append([]byte(nil), key...),
		})
	}
	sort.Slice(payload.Services, func(i, j int) bool {
		return payload.Services[i].ServiceID < payload.Services[j].ServiceID
	})

	for key := range a.consumed {
		payload.Consumed = append(payload.Consumed, snapshotConsumed{
			ClientID:  key.ClientID,
			ServiceID: key.ServiceID,
			Timestamp: key.Timestamp,
		})
	}
	sort.Slice(payload.Consumed, func(i, j int) bool {
		if payload.Consumed[i].ClientID != payload.Consumed[j].ClientID {
			return payload.Consumed[i].ClientID < payload.Consumed[j].ClientID
		}
		if payload.Consumed[i].ServiceID != payload.Consumed[j].ServiceID {
			return payload.Consumed[i].ServiceID < payload.Consumed[j].ServiceID
		}
		return payload.Consumed[i].Timestamp < payload.Consumed[j].Timestamp
	})

	for _, rec := range a.exchanges {
		payload.Exchanges = append(payload.Exchanges, snapshotExchange{
			ExchangeID:       rec.id,
			ClientID:         rec.clientID,
			ServiceID:        rec.serviceID,
			Timestamp:        rec.timestamp,
			Nonce:            append([]byte(nil), rec.nonce...),
			Subkey:           append([]byte(nil), rec.subkey...),
			State:            rec.state,
			Confirmed:        rec.confirmed,
			CreatedAt:        rec.createdAt,
			Confirmation:     append([]byte(nil), rec.confirmation...),
			SentSequence:     rec.sentSequence,
			ReceivedSequence: rec.receivedSequence,
		})
	}
	sort.Slice(payload.Exchanges, func(i, j int) bool {
		return payload.Exchanges[i].ExchangeID < payload.Exchanges[j].ExchangeID
	})

	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(rawPayload)
	envelope := snapshotEnvelope{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Digest:  hex.EncodeToString(digest[:]),
		Payload: append(json.RawMessage(nil), rawPayload...),
	}
	return json.Marshal(envelope)
}

// Restore replaces the whole registry state from a snapshot.
func (a *ApSubkeyConfirmation) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if envelope.Digest != hex.EncodeToString(sum[:]) {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrBadSnapshot
	}
	services, consumed, exchanges, err := validateSnapshot(payload)
	if err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = ApConfig{
		ReplayWindow: payload.Config.ReplayWindow,
		MaxExchanges: payload.Config.MaxExchanges,
	}
	a.now = payload.Now
	a.services = services
	a.consumed = consumed
	a.exchanges = exchanges
	a.nextExchangeID = payload.NextExchangeID
	a.replays = payload.Replays
	a.sealedMessages = payload.SealedMessages
	a.openedMessages = payload.OpenedMessages
	return nil
}

func validateSnapshot(payload snapshotPayload) (map[string][]byte, map[replayKey]struct{}, map[string]*exchangeRecord, error) {
	if payload.Replays < 0 || payload.SealedMessages < 0 || payload.OpenedMessages < 0 {
		return nil, nil, nil, ErrBadSnapshot
	}

	services := make(map[string][]byte, len(payload.Services))
	for _, service := range payload.Services {
		if strings.TrimSpace(service.ServiceID) == "" || len(service.SessionKey) == 0 {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := services[service.ServiceID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		services[service.ServiceID] = append([]byte(nil), service.SessionKey...)
	}

	consumed := make(map[replayKey]struct{}, len(payload.Consumed))
	for _, item := range payload.Consumed {
		if strings.TrimSpace(item.ClientID) == "" || strings.TrimSpace(item.ServiceID) == "" {
			return nil, nil, nil, ErrBadSnapshot
		}
		key := replayKey{
			ClientID:  item.ClientID,
			ServiceID: item.ServiceID,
			Timestamp: item.Timestamp,
		}
		if _, exists := consumed[key]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		consumed[key] = struct{}{}
	}

	exchanges := make(map[string]*exchangeRecord, len(payload.Exchanges))
	for _, item := range payload.Exchanges {
		if strings.TrimSpace(item.ExchangeID) == "" ||
			strings.TrimSpace(item.ClientID) == "" ||
			strings.TrimSpace(item.ServiceID) == "" ||
			item.Timestamp.IsZero() ||
			len(item.Subkey) == 0 {
			return nil, nil, nil, ErrBadSnapshot
		}
		if item.State < ApSubkeyRegistered || item.State > ApDisconnected {
			return nil, nil, nil, ErrBadSnapshot
		}
		if item.State == ApChannelReady && !item.Confirmed {
			return nil, nil, nil, ErrBadSnapshot
		}
		if item.State == ApDisconnected && item.Confirmed {
			return nil, nil, nil, ErrBadSnapshot
		}
		if (item.State == ApConfirmationIssued || item.State == ApChannelReady) && len(item.Confirmation) == 0 {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := exchanges[item.ExchangeID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		exchanges[item.ExchangeID] = &exchangeRecord{
			id:               item.ExchangeID,
			clientID:         item.ClientID,
			serviceID:        item.ServiceID,
			timestamp:        item.Timestamp,
			nonce:            append([]byte(nil), item.Nonce...),
			subkey:           append([]byte(nil), item.Subkey...),
			state:            item.State,
			confirmed:        item.Confirmed,
			createdAt:        item.CreatedAt,
			confirmation:     append([]byte(nil), item.Confirmation...),
			sentSequence:     item.SentSequence,
			receivedSequence: item.ReceivedSequence,
		}
	}
	return services, consumed, exchanges, nil
}
