package events

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"example.com/go-backend/internal/platform/jobs"
)

// Registry maps event (type, version) pairs to subscribers. Features add their
// subscribers at startup, before the job runner is built; an event nobody
// subscribes to costs nothing.
type Registry struct {
	mu   sync.RWMutex
	subs map[key][]subscriber
}

type key struct {
	eventType string
	version   int
}

type subscriber struct {
	name   string
	handle func(ctx context.Context, env Envelope) error
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry { return &Registry{subs: map[key][]subscriber{}} }

// Subscribe registers handler for events of eventType at version. name identifies
// the subscriber (unique per event) and is stored with each delivery job, so it
// must stay stable. payload is the decoded body of the event.
//
// Handlers must be idempotent: delivery is at least once. Cross-feature reactions
// subscribe to the producing feature's public events package.
//
// Subscribe panics on an empty name or one already registered for the event.
func Subscribe[T any](r *Registry, name, eventType string, version int, handler func(ctx context.Context, env Envelope, payload T) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := key{eventType, version}
	if name == "" {
		panic("events: subscriber name must not be empty")
	}
	for _, s := range r.subs[k] {
		if s.name == name {
			panic(fmt.Sprintf("events: subscriber %q is already registered for %s v%d", name, eventType, version))
		}
	}
	r.subs[k] = append(r.subs[k], subscriber{
		name: name,
		handle: func(ctx context.Context, env Envelope) error {
			var p T
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				return jobs.Cancel(fmt.Errorf("decode %s v%d payload for %s: %w", eventType, version, name, err))
			}
			return handler(ctx, env, p)
		},
	})
}

func (r *Registry) forEvent(eventType string, version int) []subscriber {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.subs[key{eventType, version}]
}

func (r *Registry) find(name, eventType string, version int) (subscriber, bool) {
	for _, s := range r.forEvent(eventType, version) {
		if s.name == name {
			return s, true
		}
	}
	return subscriber{}, false
}

// DeliverArgs is the job that delivers one event to one subscriber.
type DeliverArgs struct {
	Subscriber string   `json:"subscriber"`
	Envelope   Envelope `json:"envelope"`
}

// Kind implements jobs.Args.
func (DeliverArgs) Kind() string { return "event.deliver" }

// Outbox is the transactional outbox, a Publisher that turns events into
// delivery jobs inside the caller's active transaction (via jobs.Enqueuer.EnqueueTx).
type Outbox struct {
	reg      *Registry
	enqueuer jobs.Enqueuer
}

// NewOutbox returns an Outbox backed by enqueuer.
func NewOutbox(reg *Registry, enqueuer jobs.Enqueuer) *Outbox {
	return &Outbox{reg: reg, enqueuer: enqueuer}
}

// Publish implements Publisher: it enqueues one delivery job per subscriber of
// each envelope strictly inside the active transaction in ctx (failing closed
// with tx.ErrNoActiveTransaction if no transaction is active).
func (p *Outbox) Publish(ctx context.Context, envelopes ...Envelope) error {
	for _, env := range envelopes {
		for _, s := range p.reg.forEvent(env.Type, env.Version) {
			args := DeliverArgs{Subscriber: s.name, Envelope: env}
			if err := p.enqueuer.EnqueueTx(ctx, args, &jobs.InsertOpts{UniqueByArgs: true}); err != nil {
				return fmt.Errorf("outbox %s for %s: %w", env.Type, s.name, err)
			}
		}
	}
	return nil
}

type deliverWorker struct{ reg *Registry }

// Work routes the event to its subscriber. A subscriber that no longer exists is
// a permanent failure; handler errors retry with backoff.
func (w deliverWorker) Work(ctx context.Context, args DeliverArgs) error {
	s, ok := w.reg.find(args.Subscriber, args.Envelope.Type, args.Envelope.Version)
	if !ok {
		return jobs.Cancel(fmt.Errorf("no subscriber %q for %s v%d", args.Subscriber, args.Envelope.Type, args.Envelope.Version))
	}
	return s.handle(ctx, args.Envelope)
}

// RegisterWorker registers the delivery worker. Call it once, after features have
// registered their subscribers.
func RegisterWorker(jr *jobs.Registry, reg *Registry) {
	jobs.Register[DeliverArgs](jr, deliverWorker{reg: reg})
}
