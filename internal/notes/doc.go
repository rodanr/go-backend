// Package notes is the reference feature: personal notes owned by one user.
//
// Everything about a feature lives under its own folder, one package per layer:
//
//	notes/            the entity: Note and its rules (note.go), domain errors
//	                  (errors.go) and the Repository interface (repository.go)
//	notes/service     the use cases, one file each (create.go, ...)
//	notes/repository the Repository over Postgres (SQL, locking, row mapping)
//	notes/handler     HTTP handlers (JSON <-> use case, nothing else)
//	notes/events      the public event contract (other features may import it)
//
// Where do I write what?
//
//	a business rule                 -> note.go (a method on the entity)
//	a use case / sequence of steps  -> notes/service, its own file (create.go, ...)
//	SQL, saving, locking            -> notes/repository and notes.sql
//	JSON/HTTP mapping               -> notes/handler
//	an API change                   -> api/*.yaml, then `make gen`
//
// The request flows handler -> service -> entity rules -> repository -> database.
// This package is the entity layer: it holds rules and decides business meaning,
// and imports only the standard library, platform/errs, platform/ids and its own
// events. The service orchestrates (load, call the entity, save, say which events
// happened) and never imports net/http, SQL or generated code.
package notes
