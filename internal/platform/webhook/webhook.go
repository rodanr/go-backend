// Package webhook receives events from third-party providers safely behind
// technology-agnostic persistence (Store), transaction (tx.Manager) and job
// (jobs.Enqueuer) ports.
package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/tx"
)

// Event identifies one delivery.
type Event struct {
	ID   string // the provider's unique event id
	Type string // for example "invoice.paid"
}

// ErrInvalidSignature is returned by a Verifier when the signature is missing or wrong.
var ErrInvalidSignature = errors.New("webhook: invalid signature")

// Verifier authenticates a delivery. body is the exact raw request body.
type Verifier interface {
	Verify(r *http.Request, body []byte) (Event, error)
}

// Handler processes one accepted event in a background worker.
type Handler func(ctx context.Context, e Event) error

// Store persists webhook deduplication records. Concrete adapters live in
// internal/infra/ (for example internal/infra/postgres).
type Store interface {
	// RecordOnce inserts (provider, eventID, eventType) if not already present,
	// returning true when newly inserted and false on a duplicate delivery.
	RecordOnce(ctx context.Context, provider, eventID, eventType string) (inserted bool, err error)
	// MarkProcessed records when an accepted delivery finished processing.
	MarkProcessed(ctx context.Context, provider, eventID string) error
	// PurgeBefore deletes up to limit records older than retention and returns
	// how many were removed.
	PurgeBefore(ctx context.Context, retention time.Duration, limit int) (int, error)
}

const maxBody = 1 << 20

// Registry holds the providers a project accepts webhooks from.
type Registry struct {
	providers map[string]Verifier
	handlers  map[string]map[string]Handler
	receiving chan struct{}
}

const maxConcurrentDeliveries = 16

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry {
	return &Registry{
		providers: map[string]Verifier{}, handlers: map[string]map[string]Handler{},
		receiving: make(chan struct{}, maxConcurrentDeliveries),
	}
}

var providerName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,49}$`)

// Add accepts webhooks from provider at POST /webhooks/<provider>.
func (r *Registry) Add(provider string, v Verifier) {
	if !providerName.MatchString(provider) {
		panic(fmt.Sprintf("webhook: provider name %q must match %s", provider, providerName))
	}
	r.providers[provider] = v
}

// Handle registers the handler for one event type of a provider.
func (r *Registry) Handle(provider, eventType string, h Handler) {
	if r.handlers[provider] == nil {
		r.handlers[provider] = map[string]Handler{}
	}
	r.handlers[provider][eventType] = h
}

// ProcessArgs is the job that processes one accepted event.
type ProcessArgs struct {
	Provider  string `json:"provider"`
	EventID   string `json:"event_id"`
	EventType string `json:"event_type"`
}

// Kind implements jobs.Args.
func (ProcessArgs) Kind() string { return "webhook.process" }

// Mount registers POST /webhooks/<provider> for every provider on mux.
func (r *Registry) Mount(mux *http.ServeMux, txMgr tx.Manager, store Store, enqueuer jobs.Enqueuer, resp *httpx.Responder, log *slog.Logger) {
	for provider, verifier := range r.providers {
		mux.Handle("POST /webhooks/"+provider, receiver{
			provider: provider, verifier: verifier, txMgr: txMgr, store: store,
			enqueuer: enqueuer, resp: resp, log: log, receiving: r.receiving,
		})
	}
}

type receiver struct {
	provider  string
	verifier  Verifier
	txMgr     tx.Manager
	store     Store
	enqueuer  jobs.Enqueuer
	resp      *httpx.Responder
	log       *slog.Logger
	receiving chan struct{}
}

func (rc receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	ctx := req.Context()
	select {
	case rc.receiving <- struct{}{}:
		defer func() { <-rc.receiving }()
	default:
		rc.resp.Error(w, req, errs.ErrUnavailable)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxBody))
	if err != nil {
		rc.resp.RequestDecodeError(w, req, err)
		return
	}

	event, err := rc.verifier.Verify(req, body)
	if err != nil {
		rc.log.WarnContext(ctx, "webhook rejected", "provider", rc.provider, "reason", err)
		rc.resp.Error(w, req, errs.ErrUnauthenticated)
		return
	}
	if event.ID == "" || event.Type == "" {
		rc.resp.Status(w, req, http.StatusBadRequest, errs.CodeInvalidRequest, "event id and type are required")
		return
	}

	err = rc.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		inserted, err := rc.store.RecordOnce(txCtx, rc.provider, event.ID, event.Type)
		if err != nil {
			return fmt.Errorf("record webhook event: %w", err)
		}
		if !inserted {
			return nil
		}
		return rc.enqueuer.EnqueueTx(txCtx, ProcessArgs{Provider: rc.provider, EventID: event.ID, EventType: event.Type}, nil)
	})
	if err != nil {
		rc.resp.Error(w, req, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

type processWorker struct {
	reg   *Registry
	store Store
	log   *slog.Logger
}

func (w processWorker) Work(ctx context.Context, a ProcessArgs) error {
	if _, known := w.reg.providers[a.Provider]; !known {
		return jobs.Cancel(fmt.Errorf("webhook: no provider %q is registered", a.Provider))
	}
	if h, ok := w.reg.handlers[a.Provider][a.EventType]; ok {
		if err := h(ctx, Event{ID: a.EventID, Type: a.EventType}); err != nil {
			return err
		}
	} else {
		w.log.DebugContext(ctx, "webhook event has no handler; ignored", "provider", a.Provider, "type", a.EventType)
	}
	if err := w.store.MarkProcessed(ctx, a.Provider, a.EventID); err != nil {
		return fmt.Errorf("mark webhook event processed: %w", err)
	}
	return nil
}

// PurgeArgs is the periodic housekeeping job for webhook deduplication records.
type PurgeArgs struct{}

// Kind implements jobs.Args.
func (PurgeArgs) Kind() string { return "webhook.purge" }

type purgeWorker struct{ store Store }

const (
	retention       = 90 * 24 * time.Hour
	purgeBatch      = 1000
	maxPurgeBatches = 100_000
)

func (w purgeWorker) Work(ctx context.Context, _ PurgeArgs) error {
	for range maxPurgeBatches {
		n, err := w.store.PurgeBefore(ctx, retention, purgeBatch)
		if err != nil {
			return fmt.Errorf("purge webhook events: %w", err)
		}
		if n < purgeBatch {
			return nil
		}
	}
	return nil
}

// RegisterJobs registers the processing worker and the daily purge.
func (r *Registry) RegisterJobs(jr *jobs.Registry, store Store, log *slog.Logger) {
	jobs.Register[ProcessArgs](jr, processWorker{reg: r, store: store, log: log})
	jobs.Register[PurgeArgs](jr, purgeWorker{store: store})
	jobs.RegisterPeriodic(jr, 24*time.Hour, func() PurgeArgs { return PurgeArgs{} })
}

// DefaultTolerance is how far a delivery's timestamp may be from now.
const DefaultTolerance = 5 * time.Minute

// HMACVerifier authenticates deliveries signed with HMAC-SHA256 over
// "<timestamp>\n<event id>\n<event type>\n<raw body>", hex-encoded
// (optionally prefixed "sha256=") in a header.
type HMACVerifier struct {
	Secret          []byte
	SignatureHeader string
	TimestampHeader string
	EventIDHeader   string
	EventTypeHeader string
	Tolerance       time.Duration
	Clock           clock.Clock
}

// NewHMACVerifier validates its configuration.
func NewHMACVerifier(secret []byte, signatureHeader, timestampHeader, eventIDHeader, eventTypeHeader string, clk clock.Clock) (*HMACVerifier, error) {
	if len(secret) < 16 {
		return nil, errors.New("webhook: signing secret must be at least 16 bytes")
	}
	if signatureHeader == "" || timestampHeader == "" || eventIDHeader == "" || eventTypeHeader == "" {
		return nil, errors.New("webhook: signature, timestamp, event id and event type headers are required")
	}
	if clk == nil {
		return nil, errors.New("webhook: a clock is required")
	}
	return &HMACVerifier{
		Secret: secret, SignatureHeader: signatureHeader, TimestampHeader: timestampHeader,
		EventIDHeader: eventIDHeader, EventTypeHeader: eventTypeHeader, Tolerance: DefaultTolerance, Clock: clk,
	}, nil
}

// Verify implements Verifier.
func (v *HMACVerifier) Verify(r *http.Request, body []byte) (Event, error) {
	got, err := hex.DecodeString(strings.TrimPrefix(r.Header.Get(v.SignatureHeader), "sha256="))
	if err != nil || len(got) == 0 {
		return Event{}, ErrInvalidSignature
	}
	seconds, err := strconv.ParseInt(r.Header.Get(v.TimestampHeader), 10, 64)
	if err != nil {
		return Event{}, ErrInvalidSignature
	}
	tolerance := v.Tolerance
	if tolerance <= 0 {
		tolerance = DefaultTolerance
	}
	if skew := v.Clock.Now().Sub(time.Unix(seconds, 0)); skew > tolerance || skew < -tolerance {
		return Event{}, ErrInvalidSignature
	}

	event := Event{ID: r.Header.Get(v.EventIDHeader), Type: r.Header.Get(v.EventTypeHeader)}
	if hasControl(event.ID) || hasControl(event.Type) {
		return Event{}, ErrInvalidSignature
	}
	mac := hmac.New(sha256.New, v.Secret)
	for _, part := range []string{strconv.FormatInt(seconds, 10), event.ID, event.Type} {
		mac.Write([]byte(part))
		mac.Write([]byte{'\n'})
	}
	mac.Write(body)
	if !hmac.Equal(got, mac.Sum(nil)) {
		return Event{}, ErrInvalidSignature
	}
	return event, nil
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}
