package bootstrap

import (
	"runtime"

	identityhandler "example.com/go-backend/internal/identity/handler"
	identityrepo "example.com/go-backend/internal/identity/repository"
	identitysvc "example.com/go-backend/internal/identity/service"
	identityworker "example.com/go-backend/internal/identity/worker"
	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/password"
)

// wireIdentity builds the identity feature: repository -> service -> handler,
// and registers its event subscribers and background jobs.
func wireIdentity(d deps) (*identitysvc.Service, *identityhandler.Handler) {
	cfg := identitysvc.DefaultConfig()
	cfg.OpenSignup = d.cfg.SignupMode == config.SignupOpen

	svc := identitysvc.New(
		identityrepo.New(d.pool, d.publisher),
		// At most min(4, CPUs) concurrent hashes bounds memory on small hosts.
		password.NewHasher(password.Default(), min(4, runtime.NumCPU())),
		identityMailer{q: mail.NewQueue(d.jobClient)}, d.limiter, d.jobClient, d.clock, d.log, cfg,
	)
	identityworker.Register(d.jobReg, d.evReg, svc)
	return svc, identityhandler.New(svc)
}
