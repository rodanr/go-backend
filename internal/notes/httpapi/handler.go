// Package httpapi is the HTTP layer of the notes feature: it implements the
// generated strict-server methods by mapping requests to use-case inputs and
// results to responses. No business rules, no SQL, no error-to-status logic:
// failures are returned and platform/httpx turns them into problem responses.
package httpapi

import (
	"context"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"example.com/go-backend/internal/gen/api"
	"example.com/go-backend/internal/notes/domain"
	"example.com/go-backend/internal/notes/service"
	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/ids"
)

// Handler implements the notes operations of api.StrictServerInterface.
type Handler struct {
	svc *service.Service
}

// New returns a Handler.
func New(svc *service.Service) *Handler { return &Handler{svc: svc} }

// CreateNote implements POST /v1/notes.
func (h *Handler) CreateNote(ctx context.Context, req api.CreateNoteRequestObject) (api.CreateNoteResponseObject, error) {
	owner, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	note, err := h.svc.Create(ctx, owner, service.CreateInput{Title: req.Body.Title, Body: deref(req.Body.Body)})
	if err != nil {
		return nil, err
	}
	etag, location := httpx.ETag(note.Version), "/v1/notes/"+note.ID.String()
	return api.CreateNote201JSONResponse{
		Body:    toNote(note),
		Headers: api.CreateNote201ResponseHeaders{ETag: &etag, Location: &location},
	}, nil
}

// ListNotes implements GET /v1/notes.
func (h *Handler) ListNotes(ctx context.Context, req api.ListNotesRequestObject) (api.ListNotesResponseObject, error) {
	owner, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	res, err := h.svc.List(ctx, owner, service.ListInput{
		Limit: req.Params.Limit, Cursor: deref(req.Params.Cursor), IncludeArchived: deref(req.Params.Archived),
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.Note, len(res.Items))
	for i, n := range res.Items {
		items[i] = toNote(n)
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
	note, err := h.svc.Get(ctx, owner, ids.ID(req.Id))
	if err != nil {
		return nil, err
	}
	etag := httpx.ETag(note.Version)
	return api.GetNote200JSONResponse{Body: toNote(note), Headers: api.GetNote200ResponseHeaders{ETag: &etag}}, nil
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
	note, err := h.svc.Update(ctx, actor, ids.ID(req.Id), service.UpdateInput{
		Title: req.Body.Title, Body: deref(req.Body.Body), IfVersion: ifVersion,
	})
	if err != nil {
		return nil, err
	}
	etag := httpx.ETag(note.Version)
	return api.UpdateNote200JSONResponse{Body: toNote(note), Headers: api.UpdateNote200ResponseHeaders{ETag: &etag}}, nil
}

// ArchiveNote implements POST /v1/notes/{id}/archive.
func (h *Handler) ArchiveNote(ctx context.Context, req api.ArchiveNoteRequestObject) (api.ArchiveNoteResponseObject, error) {
	actor, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.svc.Archive(ctx, actor, ids.ID(req.Id)); err != nil {
		return nil, err
	}
	return api.ArchiveNote204Response{}, nil
}

func toNote(n *domain.Note) api.Note {
	return api.Note{
		Id: openapi_types.UUID(n.ID), Title: n.Title, Body: n.Body, Archived: n.Archived(), ArchivedAt: n.ArchivedAt,
		CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt, Version: n.Version,
	}
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
