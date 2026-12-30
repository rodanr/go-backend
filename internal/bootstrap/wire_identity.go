package bootstrap

import (
	"context"
	"runtime"

	identityhttp "example.com/go-backend/internal/features/identity/adapters/httpapi"
	identitypg "example.com/go-backend/internal/features/identity/adapters/postgres"
	identityworker "example.com/go-backend/internal/features/identity/adapters/worker"
	identityapp "example.com/go-backend/internal/features/identity/app"
	identitycmd "example.com/go-backend/internal/features/identity/app/command"
	identityqry "example.com/go-backend/internal/features/identity/app/query"
	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/password"
)

type queryAuthenticator struct {
	q identityqry.AuthenticateHandlerContract
}

func (a queryAuthenticator) Authenticate(ctx context.Context, accessToken string) (authctx.Principal, error) {
	return a.q.Handle(ctx, identityqry.Authenticate{AccessToken: accessToken})
}

// wireIdentity builds the identity feature: outbound postgres adapter ->
// decorated CQRS command & query handlers -> app.Application -> inbound httpapi,
// worker, authenticator, and admin facade.
func wireIdentity(d deps) (identityapp.Commands, authctx.Authenticator, *identityhttp.Handler) {
	cfg := identityapp.DefaultConfig()
	cfg.OpenSignup = d.cfg.SignupMode == config.SignupOpen
	cfg.PublicURL = d.cfg.PublicURL

	repo := identitypg.New(d.pool)
	hasher := password.NewHasher(password.Default(), min(4, runtime.NumCPU()))
	mailQueue := mail.NewQueue(d.jobClient)

	application := identityapp.Application{
		Commands: identityapp.Commands{
			Signup: cqrs.DecorateCommand("identity.signup",
				identitycmd.NewSignupHandler(repo, repo, repo, hasher, d.limiter, d.txMgr, d.publisher, mailQueue, d.clock, d.log, cfg), d.cqrs),
			VerifyEmail: cqrs.DecorateCommand("identity.verify_email",
				identitycmd.NewVerifyEmailHandler(repo, repo, hasher, d.txMgr, d.publisher, d.clock), d.cqrs),
			Login: cqrs.DecorateCommandResult("identity.login",
				identitycmd.NewLoginHandler(repo, repo, hasher, d.limiter, d.txMgr, d.publisher, d.clock, cfg), d.cqrs),
			Refresh: cqrs.DecorateCommandResult("identity.refresh",
				identitycmd.NewRefreshHandler(repo, d.clock, d.log, cfg), d.cqrs),
			Logout: cqrs.DecorateCommand("identity.logout",
				identitycmd.NewLogoutHandler(repo, d.clock), d.cqrs),
			LogoutAll: cqrs.DecorateCommand("identity.logout_all",
				identitycmd.NewLogoutAllHandler(repo, d.clock), d.cqrs),
			RevokeSession: cqrs.DecorateCommand("identity.revoke_session",
				identitycmd.NewRevokeSessionHandler(repo, d.clock), d.cqrs),
			ChangePassword: cqrs.DecorateCommand("identity.change_password",
				identitycmd.NewChangePasswordHandler(repo, repo, hasher, d.txMgr, d.publisher, d.clock), d.cqrs),
			RequestPasswordReset: cqrs.DecorateCommand("identity.request_password_reset",
				identitycmd.NewRequestPasswordResetHandler(d.limiter, d.jobClient), d.cqrs),
			HandlePasswordReset: cqrs.DecorateCommand("identity.handle_password_reset",
				identitycmd.NewHandlePasswordResetHandler(repo, repo, d.txMgr, mailQueue, d.clock, cfg), d.cqrs),
			ConfirmPasswordReset: cqrs.DecorateCommand("identity.confirm_password_reset",
				identitycmd.NewConfirmPasswordResetHandler(repo, repo, repo, hasher, d.txMgr, d.publisher, d.clock), d.cqrs),
			DeleteAccount: cqrs.DecorateCommand("identity.delete_account",
				identitycmd.NewDeleteAccountHandler(repo, repo, repo, hasher, d.txMgr, d.publisher, d.clock), d.cqrs),
			AdminCreateInvite: cqrs.DecorateCommandResult("identity.admin_create_invite",
				identitycmd.NewAdminCreateInviteHandler(repo, d.clock, cfg), d.cqrs),
			AdminCreateUser: cqrs.DecorateCommandResult("identity.admin_create_user",
				identitycmd.NewAdminCreateUserHandler(repo, hasher, d.txMgr, d.publisher, d.clock), d.cqrs),
			AdminRevokeSessions: cqrs.DecorateCommand("identity.admin_revoke_sessions",
				identitycmd.NewAdminRevokeSessionsHandler(repo, repo, d.clock), d.cqrs),
			AdminDeleteAccount: cqrs.DecorateCommand("identity.admin_delete_account",
				identitycmd.NewAdminDeleteAccountHandler(repo, repo, repo, d.txMgr, d.publisher, d.clock), d.cqrs),
			Cleanup: cqrs.DecorateCommand("identity.cleanup",
				identitycmd.NewCleanupHandler(repo, d.clock, d.log), d.cqrs),
			RecordAudit: cqrs.DecorateCommand("identity.record_audit",
				identitycmd.NewRecordAuditHandler(repo), d.cqrs),
		},
		Queries: identityapp.Queries{
			GetMe: cqrs.DecorateQuery("identity.get_me",
				identityqry.NewGetMeHandler(repo), d.cqrs),
			ListSessions: cqrs.DecorateQuery("identity.list_sessions",
				identityqry.NewListSessionsHandler(repo, d.clock, cfg.MaxSessionAge), d.cqrs),
			Authenticate: cqrs.DecorateQuery("identity.authenticate",
				identityqry.NewAuthenticateHandler(repo, d.clock, cfg.MaxSessionAge), d.cqrs),
		},
	}

	identityworker.Register(d.jobReg, d.evReg, application.Commands)
	return application.Commands, queryAuthenticator{q: application.Queries.Authenticate}, identityhttp.New(application)
}
