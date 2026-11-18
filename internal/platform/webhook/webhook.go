// Package webhook receives events from third-party providers (payments, document
// parsing, workflow engines) safely.
//
// A delivery is accepted in four steps, all before answering 200: read the raw
// body (size limited), verify the provider's signature over exactly those bytes,
// record the event id in webhook_events (a duplicate is acknowledged and ignored),
// and enqueue a job to process it, in the same transaction as the record. The
// provider gets a fast answer; processing happens in a worker, with retries.
//
// Handlers must be idempotent and should re-fetch the event's current state from
// the provider by id instead of trusting the order in which events arrive. No
// payload is stored, so personal data in provider payloads never lands here.
//
// This package knows nothing about any specific provider: a provider is a
// Verifier plus handlers registered by the project that uses it (see
// docs/extending.md for a Stripe example).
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
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/pg"
)

// Event identifies one delivery.
type Event struct {
	ID   string // the provider's unique event id
	Type string // for example "invoice.paid"
}

// ErrInvalidSignature is returned by a Verifier when the signature is missing or wrong.
var ErrInvalidSignature = errors.New("webhook: invalid signature")

// Verifier authenticates a delivery. body is the exact raw request body: do not
// re-encode it before checking the signature.
type Verifier interface {
	Verify(r *http.Request, body []byte) (Event, error)
}

// Handler processes one accepted event. It runs in a background job, may run more
// than once, and should fetch the current state from the provider by e.ID.
type Handler func(ctx context.Context, e Event) error

// DB is what the receiver and worker need from the pool.
type DB interface {
	pg.Querier
	pg.Beginner
}

// maxBody caps a webhook body. Provider payloads are small; anything larger is
// refused rather than buffered.
const maxBody = 1 << 20

// Registry holds the providers a project accepts webhooks from.
type Registry struct {
	providers map[string]Verifier
	handlers  map[string]map[string]Handler
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry {
	return &Registry{providers: map[string]Verifier{}, handlers: map[string]map[string]Handler{}}
}

// Add accepts webhooks from provider at POST /webhooks/<provider>.
func (r *Registry) Add(provider string, v Verifier) {
	r.providers[provider] = v
}

// Handle registers the handler for one event type of a provider. Event types
// with no handler are acknowledged and ignored.
func (r *Registry) Handle(provider, eventType string, h Handler) {
	if r.handlers[provider] == nil {
		r.handlers[provider] = map[string]Handler{}
	}
	r.handlers[provider][eventType] = h
}

// ProcessArgs is the job that processes one accepted event. Ids only: the payload
// is not stored.
type ProcessArgs struct {
	Provider  string `json:"provider"`
	EventID   string `json:"event_id"`
	EventType string `json:"event_type"`
}

// Kind implements jobs.Args.
func (ProcessArgs) Kind() string { return "webhook.process" }

// Mount registers POST /webhooks/<provider> for every provider on mux. These
// routes sit outside the OpenAPI contract (they need the raw body).
func (r *Registry) Mount(mux *http.ServeMux, db DB, client *jobs.Client, resp *httpx.Responder, log *slog.Logger) {
	for provider, verifier := range r.providers {
		mux.Handle("POST /webhooks/"+provider, receiver{provider: provider, verifier: verifier, db: db, client: client, resp: resp, log: log})
	}
}

type receiver struct {
	provider string
	verifier Verifier
	db       DB
	client   *jobs.Client
	resp     *httpx.Responder
	log      *slog.Logger
}

func (rc receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	ctx := req.Context()
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxBody))
	if err != nil {
		rc.resp.RequestDecodeError(w, req, err)
		return
	}

	event, err := rc.verifier.Verify(req, body)
	if err != nil {
		// Same answer for a missing and a wrong signature; never say which.
		rc.log.WarnContext(ctx, "webhook rejected", "provider", rc.provider, "reason", err)
		rc.resp.Error(w, req, errs.ErrUnauthenticated)
		return
	}
	if event.ID == "" || event.Type == "" {
		rc.resp.Status(w, req, http.StatusBadRequest, errs.CodeInvalidRequest, "event id and type are required")
		return
	}

	err = pg.InTx(ctx, rc.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO webhook_events (provider, event_id, event_type)
			VALUES ($1, $2, $3)
			ON CONFLICT (provider, event_id) DO NOTHING`, rc.provider, event.ID, event.Type)
		if err != nil {
			return fmt.Errorf("record webhook event: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil // a retry of an event we already have: acknowledge, do nothing
		}
		return rc.client.InsertTx(ctx, tx, ProcessArgs{Provider: rc.provider, EventID: event.ID, EventType: event.Type}, nil)
	})
	if err != nil {
		rc.resp.Error(w, req, err) // a 5xx makes the provider retry, which is what we want
		return
	}
	w.WriteHeader(http.StatusOK)
}

type processWorker struct {
	reg *Registry
	db  DB
	log *slog.Logger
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
	_, err := w.db.Exec(ctx, `UPDATE webhook_events SET processed_at = now() WHERE provider = $1 AND event_id = $2`, a.Provider, a.EventID)
	if err != nil {
		return fmt.Errorf("mark webhook event processed: %w", err)
	}
	return nil
}

// PurgeArgs is the periodic housekeeping job for webhook_events.
type PurgeArgs struct{}

// Kind implements jobs.Args.
func (PurgeArgs) Kind() string { return "webhook.purge" }

type purgeWorker struct{ db DB }

// retention is how long dedupe records are kept. Providers retry for days, not
// months, so 90 days is generous.
const retention = 90 * 24 * time.Hour

func (w purgeWorker) Work(ctx context.Context, _ PurgeArgs) error {
	for range 100 {
		tag, err := w.db.Exec(ctx, `
			DELETE FROM webhook_events WHERE (provider, event_id) IN (
				SELECT provider, event_id FROM webhook_events WHERE received_at < now() - make_interval(secs => $1) LIMIT 1000)`,
			retention.Seconds())
		if err != nil {
			return fmt.Errorf("purge webhook events: %w", err)
		}
		if tag.RowsAffected() < 1000 {
			return nil
		}
	}
	return nil
}

// RegisterJobs registers the processing worker and the daily purge.
func (r *Registry) RegisterJobs(jr *jobs.Registry, db DB, log *slog.Logger) {
	jobs.Register[ProcessArgs](jr, processWorker{reg: r, db: db, log: log})
	jobs.Register[PurgeArgs](jr, purgeWorker{db: db})
	jobs.RegisterPeriodic(jr, 24*time.Hour, func() PurgeArgs { return PurgeArgs{} })
}

// HMACVerifier authenticates deliveries signed with HMAC-SHA256 over the raw
// body, sent hex-encoded (optionally prefixed "sha256=") in a header. It is a
// generic reference implementation and a base for providers with a simple scheme;
// providers with timestamped or multi-part signatures write their own Verifier.
type HMACVerifier struct {
	// Secret is the shared signing secret (at least 16 bytes).
	Secret []byte
	// SignatureHeader carries the hex signature, for example "X-Signature".
	SignatureHeader string
	// EventIDHeader and EventTypeHeader carry the event identity.
	EventIDHeader   string
	EventTypeHeader string
}

// NewHMACVerifier validates its configuration.
func NewHMACVerifier(secret []byte, signatureHeader, eventIDHeader, eventTypeHeader string) (*HMACVerifier, error) {
	if len(secret) < 16 {
		return nil, errors.New("webhook: signing secret must be at least 16 bytes")
	}
	if signatureHeader == "" || eventIDHeader == "" || eventTypeHeader == "" {
		return nil, errors.New("webhook: signature, event id and event type headers are required")
	}
	return &HMACVerifier{Secret: secret, SignatureHeader: signatureHeader, EventIDHeader: eventIDHeader, EventTypeHeader: eventTypeHeader}, nil
}

// Verify implements Verifier.
func (v *HMACVerifier) Verify(r *http.Request, body []byte) (Event, error) {
	got, err := hex.DecodeString(strings.TrimPrefix(r.Header.Get(v.SignatureHeader), "sha256="))
	if err != nil || len(got) == 0 {
		return Event{}, ErrInvalidSignature
	}
	mac := hmac.New(sha256.New, v.Secret)
	mac.Write(body)
	if !hmac.Equal(got, mac.Sum(nil)) {
		return Event{}, ErrInvalidSignature
	}
	return Event{ID: r.Header.Get(v.EventIDHeader), Type: r.Header.Get(v.EventTypeHeader)}, nil
}
