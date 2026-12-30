package events_test

import (
	"context"
	"testing"

	"example.com/go-backend/internal/platform/events"
)

func TestDuplicateAndEmptySubscriberNamesAreRejectedAtRegistration(t *testing.T) {
	t.Parallel()

	noop := func(context.Context, events.Envelope, struct{}) error { return nil }
	reg := events.NewRegistry()
	events.Subscribe(reg, "audit", "test.ev", 1, noop)

	for name, call := range map[string]func(){
		"duplicate": func() { events.Subscribe(reg, "audit", "test.ev", 1, noop) },
		"empty":     func() { events.Subscribe(reg, "", "test.ev", 1, noop) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s subscriber name must panic at startup", name)
				}
			}()
			call()
		}()
	}
	events.Subscribe(reg, "audit", "test.other", 1, noop)
}
