// Package mail defines the technology-agnostic transactional email ports:
// Message, Sender (delivery adapter), Queue (async enqueueing), and header
// injection validation. Concrete delivery adapters live in internal/infra/smtp.
package mail

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"example.com/go-backend/internal/platform/jobs"
)

// Message is a plain-text transactional email.
type Message struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

// Sender delivers one message. Implementations live in internal/infra/.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// Enqueuer queues messages for asynchronous delivery.
type Enqueuer interface {
	// Send validates and enqueues m in its own transaction (or active ctx tx).
	Send(ctx context.Context, m Message) error
	// SendTx validates and enqueues m strictly inside the active transaction in
	// ctx, failing closed with tx.ErrNoActiveTransaction otherwise.
	SendTx(ctx context.Context, m Message) error
}

// ErrInvalidMessage is returned for a message that must never be sent: a bad
// address or header injection.
var ErrInvalidMessage = errors.New("mail: invalid message")

// Validate rejects messages that could smuggle extra headers or recipients.
func Validate(m Message) error {
	if strings.ContainsAny(m.To, "\r\n\x00") {
		return fmt.Errorf("%w: recipient contains a control character", ErrInvalidMessage)
	}
	addr, err := mail.ParseAddress(m.To)
	if err != nil || addr.Address != m.To || addr.Name != "" {
		return fmt.Errorf("%w: recipient is not a single plain address", ErrInvalidMessage)
	}
	if strings.ContainsAny(m.Subject, "\r\n\x00") {
		return fmt.Errorf("%w: subject contains a line break or NUL", ErrInvalidMessage)
	}
	if strings.TrimSpace(m.Subject) == "" || strings.TrimSpace(m.Text) == "" {
		return fmt.Errorf("%w: subject and text are required", ErrInvalidMessage)
	}
	return nil
}

// SendArgs is the job that delivers one message.
type SendArgs struct {
	Message Message `json:"message"`
}

// Kind implements jobs.Args.
func (SendArgs) Kind() string { return "mail.send" }

// sendAttempts bounds retries of one email so single-use tokens are not kept in
// the job table longer than their validity window.
const sendAttempts = 8

// Queue enqueues messages for delivery through a jobs.Enqueuer.
type Queue struct {
	enqueuer jobs.Enqueuer
}

var _ Enqueuer = (*Queue)(nil)

// NewQueue returns a Queue backed by enqueuer.
func NewQueue(enqueuer jobs.Enqueuer) *Queue { return &Queue{enqueuer: enqueuer} }

// Send validates and enqueues the message.
func (q *Queue) Send(ctx context.Context, m Message) error {
	if err := Validate(m); err != nil {
		return err
	}
	return q.enqueuer.Enqueue(ctx, SendArgs{Message: m}, &jobs.InsertOpts{Queue: jobs.QueueCritical, MaxAttempts: sendAttempts})
}

// SendTx validates and enqueues the message strictly inside the active
// transaction in ctx.
func (q *Queue) SendTx(ctx context.Context, m Message) error {
	if err := Validate(m); err != nil {
		return err
	}
	return q.enqueuer.EnqueueTx(ctx, SendArgs{Message: m}, &jobs.InsertOpts{Queue: jobs.QueueCritical, MaxAttempts: sendAttempts})
}

type worker struct{ sender Sender }

func (w worker) Work(ctx context.Context, args SendArgs) error {
	if err := Validate(args.Message); err != nil {
		return jobs.Cancel(err) // retrying a malformed message cannot help
	}
	return w.sender.Send(ctx, args.Message)
}

// RegisterWorker registers the delivery worker with sender.
func RegisterWorker(jr *jobs.Registry, sender Sender) {
	jobs.Register[SendArgs](jr, worker{sender: sender})
}
