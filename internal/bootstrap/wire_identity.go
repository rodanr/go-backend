package bootstrap

import (
	"runtime"

	identityhttp "example.com/go-backend/internal/identity/httpapi"
	identitypg "example.com/go-backend/internal/identity/postgres"
	identitysvc "example.com/go-backend/internal/identity/service"
	identityworker "example.com/go-backend/internal/identity/worker"
	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/password"
)

// wireIdentity builds the identity feature: repository -> service -> handler,
// and registers its event subscribers and background jobs.
func wireIdentity(d deps) (*identitysvc.Service, *identityhttp.Handler) {
	cfg := identitysvc.DefaultConfig()
	cfg.OpenSignup = d.cfg.SignupMode == config.SignupOpen
	cfg.PublicURL = d.cfg.PublicURL

	svc := identitysvc.NewService(
		identitypg.New(d.pool, d.publisher),
		// At most min(4, CPUs) concurrent hashes bounds memory on small hosts.
		password.NewHasher(password.Default(), min(4, runtime.NumCPU())),
		identityMailer{q: mail.NewQueue(d.jobClient)}, d.limiter, d.jobClient, d.clock, d.log, cfg,
	)
	identityworker.Register(d.jobReg, d.evReg, svc)
	return svc, identityhttp.New(svc)
}
