package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"example.com/go-backend/internal/bootstrap"
	"example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/platform/config"
)

const adminUsage = `usage:
  app admin invite <email>              print a single-use signup invitation code
  app admin create-user <email>         create a verified account; password is read from stdin
  app admin revoke-sessions <email>     sign the account out everywhere
  app admin delete-account <email>      erase the account (no password; the same as the owner deleting it)
  app admin jobs stats                  show background job counts by state
  app admin jobs list-failed [limit]    list redacted metadata of discarded (DLQ) jobs
  app admin jobs retry <job-id>         re-enqueue a discarded job`

func admin(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) < 2 {
		return errors.New(adminUsage)
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log, err := newLogger(cfg.LogLevel, cfg.IsProduction(), stderr)
	if err != nil {
		return err
	}
	pool, err := postgres.Connect(ctx, cfg.DatabaseURL, postgres.PoolOptions{MaxConns: 2, MaxConnLifetime: postgres.DefaultPoolOptions().MaxConnLifetime, MaxConnIdleTime: postgres.DefaultPoolOptions().MaxConnIdleTime})
	if err != nil {
		return err
	}
	defer pool.Close()
	app, err := bootstrap.New(cfg, log, pool)
	if err != nil {
		return err
	}
	a := app.Admin()

	if args[0] == "jobs" {
		return adminJobs(ctx, a, args[1:], stdout)
	}
	if len(args) != 2 {
		return errors.New(adminUsage)
	}
	cmd, email := args[0], strings.TrimSpace(args[1])

	switch cmd {
	case "invite":
		code, expires, err := a.CreateInvite(ctx, email)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "invite code (shown once): %s\nvalid for %s until %s\n", code, email, expires.Format("2006-01-02 15:04 MST"))
		return err
	case "create-user":
		pw, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("read password from stdin: %w", err)
		}
		id, err := a.CreateUser(ctx, email, strings.TrimRight(pw, "\r\n"))
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "created %s (%s)\n", email, id)
		return err
	case "revoke-sessions":
		if err := a.RevokeSessions(ctx, email); err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "revoked all sessions of %s\n", email)
		return err
	case "delete-account":
		if err := a.DeleteAccount(ctx, email); err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "deleted the account of %s\n", email)
		return err
	default:
		return errors.New(adminUsage)
	}
}

func adminJobs(ctx context.Context, a *bootstrap.Admin, args []string, stdout io.Writer) error {
	switch args[0] {
	case "stats":
		s, err := a.JobStats(ctx)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "available=%d running=%d retryable=%d scheduled=%d discarded=%d\n",
			s.Available, s.Running, s.Retryable, s.Scheduled, s.Discarded)
		return err
	case "list-failed":
		limit := 50
		if len(args) == 2 {
			n, err := strconv.Atoi(args[1])
			if err != nil || n < 1 {
				return errors.New("limit must be a positive integer")
			}
			limit = n
		}
		items, err := a.ListFailedJobs(ctx, limit)
		if err != nil {
			return err
		}
		for _, it := range items {
			lastErr := ""
			if len(it.Errors) > 0 {
				lastErr = it.Errors[len(it.Errors)-1]
			}
			_, _ = fmt.Fprintf(stdout, "id=%d kind=%s attempts=%d/%d request_id=%s error=%q\n",
				it.ID, it.Kind, it.Attempt, it.MaxAttempts, it.RequestID, lastErr)
		}
		return nil
	case "retry":
		if len(args) != 2 {
			return errors.New(adminUsage)
		}
		id, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil || id < 1 {
			return errors.New("job-id must be a positive integer")
		}
		if err := a.RetryFailedJob(ctx, id); err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "re-enqueued discarded job %d\n", id)
		return err
	default:
		return errors.New(adminUsage)
	}
}
