package smtp

import (
	"context"
	"sync"

	"example.com/go-backend/internal/platform/mail"
)

// Fake is an in-memory mail.Sender for tests of code that sends email.
type Fake struct {
	mu   sync.Mutex
	sent []mail.Message
	// Err, when set, makes Send fail (to test retry behaviour).
	Err error
}

// Send records the message.
func (f *Fake) Send(_ context.Context, m mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	f.sent = append(f.sent, m)
	return nil
}

// Sent returns the messages delivered so far.
func (f *Fake) Sent() []mail.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]mail.Message(nil), f.sent...)
}
