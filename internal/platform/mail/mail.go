// Package mail queues transactional email as background jobs and defines the
// port the delivery adapters implement.
//
// Sending never happens inside a request: Queue.Send only enqueues a job, which
// takes the same time whatever the address (so response timing reveals nothing)
// and survives a provider outage (the job retries with backoff, for as long as the token in the message lives).
//
// A queued job carries the rendered message, which for password resets and
// email verification contains a single-use token. That is a deliberate, bounded
// exception to "job args are ids only": tokens expire (one hour to one day), are
// single use, and River deletes completed jobs after an hour and failed ones after a day.
package mail

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/internal/platform/jobs"
)

// Message is a plain-text transactional email.
type Message struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

// Sender delivers one message. Implementations live in internal/integrations.
type Sender interface {
	Send(ctx context.Context, m Message) error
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

// sendAttempts bounds retries of one email. With River's backoff (attempt^4
// seconds) eight attempts span about an hour and a half, which is as long as the
// single-use token in the message can still be used (a reset link lives one
// hour): retrying for weeks would only keep the token in the job row.
const sendAttempts = 8

// Queue enqueues messages for delivery.
type Queue struct {
	client *jobs.Client
}

// NewQueue returns a Queue using client (which may not be bound yet).
func NewQueue(client *jobs.Client) *Queue { return &Queue{client: client} }

// Send validates and enqueues the message in a transaction of its own. It
// returns as soon as the job is stored; delivery failures are retried by the
// worker, not reported here.
func (q *Queue) Send(ctx context.Context, m Message) error {
	if err := Validate(m); err != nil {
		return err
	}
	return q.client.Insert(ctx, SendArgs{Message: m}, &jobs.InsertOpts{MaxAttempts: sendAttempts})
}

// SendTx validates and enqueues the message inside tx: the job exists if and only
// if tx commits. Use it when the email is the consequence of a change (a token
// that was just created), so the change and the email cannot come apart.
func (q *Queue) SendTx(ctx context.Context, tx pgx.Tx, m Message) error {
	if err := Validate(m); err != nil {
		return err
	}
	return q.client.InsertTx(ctx, tx, SendArgs{Message: m}, &jobs.InsertOpts{MaxAttempts: sendAttempts})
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
