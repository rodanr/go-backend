// Package httpapi is the HTTP adapter of the notes module: it implements the
// generated strict-server methods by mapping requests to commands and results
// to responses. No business rules, no SQL, no error-to-status logic: failures
// are returned and platform/httpx turns them into problem responses.
package httpapi

import (
	"context"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"example.com/go-backend/internal/gen/api"
	"example.com/go-backend/internal/notes"
	"example.com/go-backend/internal/notes/app"
	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/ids"
)

// Handler implements the notes operations of api.StrictServerInterface.
type Handler struct {
	svc *app.Service
}

// New returns a Handler.
func New(svc *app.Service) *Handler { return &Handler{svc: svc} }

// CreateNote implements POST /v1/notes.
func (h *Handler) CreateNote(ctx context.Context, req api.CreateNoteRequestObject) (api.CreateNoteResponseObject, error) {
	owner, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	view, err := h.svc.Create(ctx, app.CreateCmd{OwnerID: owner, Title: req.Body.Title, Body: deref(req.Body.Body)})
	if err != nil {
		return nil, err
	}
	etag, location := httpx.ETag(view.Version), "/v1/notes/"+view.ID.String()
	return api.CreateNote201JSONResponse{
		Body:    toNote(view),
		Headers: api.CreateNote201ResponseHeaders{ETag: &etag, Location: &location},
	}, nil
}

// ListNotes implements GET /v1/notes.
func (h *Handler) ListNotes(ctx context.Context, req api.ListNotesRequestObject) (api.ListNotesResponseObject, error) {
	owner, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	res, err := h.svc.List(ctx, app.ListQuery{
		OwnerID: owner, Limit: req.Params.Limit, Cursor: deref(req.Params.Cursor), IncludeArchived: deref(req.Params.Archived),
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.Note, len(res.Items))
	for i, v := range res.Items {
		items[i] = toNote(v)
	}
	out := api.ListNotes200JSONResponse{Items: items}
	if res.NextCursor != "" {
		out.NextCursor = &res.NextCursor
	}
	return out, nil
}

// GetNote implements GET /v1/notes/{id}.
func (h *Handler) GetNote(ctx context.Context, req api.GetNoteRequestObject) (api.GetNoteResponseObject, error) {
	owner, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	view, err := h.svc.Get(ctx, app.GetQuery{ID: ids.ID(req.Id), OwnerID: owner})
	if err != nil {
		return nil, err
	}
	etag := httpx.ETag(view.Version)
	return api.GetNote200JSONResponse{Body: toNote(view), Headers: api.GetNote200ResponseHeaders{ETag: &etag}}, nil
}

// UpdateNote implements PUT /v1/notes/{id}.
func (h *Handler) UpdateNote(ctx context.Context, req api.UpdateNoteRequestObject) (api.UpdateNoteResponseObject, error) {
	actor, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	ifVersion, err := httpx.ParseIfMatch(req.Params.IfMatch)
	if err != nil {
		return nil, err
	}
	view, err := h.svc.Update(ctx, app.UpdateCmd{
		ID: ids.ID(req.Id), ActorID: actor, Title: req.Body.Title, Body: deref(req.Body.Body), IfVersion: ifVersion,
	})
	if err != nil {
		return nil, err
	}
	etag := httpx.ETag(view.Version)
	return api.UpdateNote200JSONResponse{Body: toNote(view), Headers: api.UpdateNote200ResponseHeaders{ETag: &etag}}, nil
}

// ArchiveNote implements POST /v1/notes/{id}/archive.
func (h *Handler) ArchiveNote(ctx context.Context, req api.ArchiveNoteRequestObject) (api.ArchiveNoteResponseObject, error) {
	actor, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.svc.Archive(ctx, app.ArchiveCmd{ID: ids.ID(req.Id), ActorID: actor}); err != nil {
		return nil, err
	}
	return api.ArchiveNote204Response{}, nil
}

func toNote(v notes.View) api.Note {
	return api.Note{
		Id: openapi_types.UUID(v.ID), Title: v.Title, Body: v.Body, Archived: v.Archived, ArchivedAt: v.ArchivedAt,
		CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, Version: v.Version,
	}
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
