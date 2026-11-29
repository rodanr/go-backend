package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"example.com/go-backend/internal/bootstrap"
	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/platform/pg"
)

const adminUsage = `usage:
  app admin invite <email>              print a single-use signup invitation code
  app admin create-user <email>         create a verified account; password is read from stdin
  app admin revoke-sessions <email>     sign the account out everywhere
  app admin delete-account <email>      erase the account (no password; the same as the owner deleting it)`

// admin runs operator commands. Passwords come from stdin, never from arguments
// (arguments are visible in process listings and shell history).
func admin(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) != 2 {
		return errors.New(adminUsage)
	}
	cmd, email := args[0], strings.TrimSpace(args[1])

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log, err := newLogger(cfg.LogLevel, cfg.IsProduction(), stderr)
	if err != nil {
		return err
	}
	pool, err := pg.Connect(ctx, cfg.DatabaseURL, pg.PoolOptions{MaxConns: 2, MaxConnLifetime: pg.DefaultPoolOptions().MaxConnLifetime, MaxConnIdleTime: pg.DefaultPoolOptions().MaxConnIdleTime})
	if err != nil {
		return err
	}
	defer pool.Close()
	app, err := bootstrap.New(cfg, log, pool)
	if err != nil {
		return err
	}
	a := app.Admin()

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
