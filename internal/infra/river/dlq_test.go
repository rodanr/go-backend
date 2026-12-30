package river_test

import (
	"context"
	"strings"
	"testing"

	"example.com/go-backend/internal/infra/river"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/testutil"
)

func TestInspectorListsDiscardedRedactedAndRetries(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	ctx := context.Background()

	var jobID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO river_job (state, attempt, max_attempts, kind, args, errors, metadata, finalized_at)
		VALUES ('discarded', 8, 8, 'mail.send', '{"message":{"text":"secret-token-xyz"}}',
		        ARRAY['{"error":"smtp refused"}'::jsonb], '{"request_id":"req-99"}'::jsonb, now())
		RETURNING id`).Scan(&jobID); err != nil {
		t.Fatal(err)
	}

	insp := river.NewInspector(pool)
	items, err := insp.ListDiscarded(ctx, 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("ListDiscarded = (%+v, %v)", items, err)
	}
	got := items[0]
	if got.ID != jobID || got.Kind != "mail.send" || got.RequestID != "req-99" || len(got.Errors) != 1 {
		t.Fatalf("unexpected item: %+v", got)
	}
	if strings.Contains(strings.Join(got.Errors, " "), "secret-token-xyz") {
		t.Fatal("DLQ item leaked secret token")
	}

	stats, err := insp.Stats(ctx)
	if err != nil || stats.Discarded != 1 {
		t.Fatalf("Stats = (%+v, %v)", stats, err)
	}

	if err := insp.RetryDiscarded(ctx, jobID); err != nil {
		t.Fatalf("RetryDiscarded: %v", err)
	}
	// Retrying a non-discarded job returns ErrNotFound.
	if err := insp.RetryDiscarded(ctx, jobID); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("second RetryDiscarded err = %v, want ErrNotFound", err)
	}
}
