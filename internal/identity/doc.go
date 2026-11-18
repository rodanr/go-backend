// Package identity is the account and session feature: registration, sign-in,
// token refresh and password recovery.
//
// Everything about the feature lives under its own folder, one package per layer:
//
//	identity/            the entity: User, Email and their rules (user.go, email.go,
//	                     password_policy.go), domain errors (errors.go) and the
//	                     Repository interface with its data types (repository.go)
//	identity/service     the use cases, one file each (login.go, signup.go, ...),
//	                     plus ports (ports.go), jobs (jobs.go), event subscribers
//	                     (subscribers.go) and outgoing mail (notify.go)
//	identity/repository  the Repository over Postgres (SQL, locking, row mapping)
//	identity/handler     HTTP handlers (JSON <-> use case, nothing else)
//	identity/events      the public event contract (other features may import it)
//
// Where do I write what?
//
//	a rule about emails, passwords, throttling -> user.go, email.go, password_policy.go
//	a use case / sequence of steps             -> identity/service, its own file
//	SQL, saving, locking                       -> identity/repository and identity.sql
//	JSON/HTTP mapping                          -> identity/handler
//
// This package is the entity layer: it holds rules and decides business meaning,
// and imports only the standard library, platform/errs, platform/ids and its own
// events. The service orchestrates and never imports net/http, SQL or generated
// code.
package identity
