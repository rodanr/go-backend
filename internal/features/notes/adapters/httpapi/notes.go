package httpapi

import (
	"context"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"example.com/go-backend/internal/features/notes/app/command"
	"example.com/go-backend/internal/features/notes/app/query"
	"example.com/go-backend/internal/gen/api"
	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/ids"
)

// CreateNote implements POST /v1/notes.
func (h *Handler) CreateNote(ctx context.Context, req api.CreateNoteRequestObject) (api.CreateNoteResponseObject, error) {
	owner, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	note, err := h.app.Commands.Create.Handle(ctx, command.CreateNote{
		OwnerID: owner,
		Title:   req.Body.Title,
		Body:    deref(req.Body.Body),
	})
	if err != nil {
		return nil, err
	}
	etag, location := httpx.ETag(note.Version), "/v1/notes/"+note.ID.String()
	return api.CreateNote201JSONResponse{
		Body:    toCommandNote(note),
		Headers: api.CreateNote201ResponseHeaders{ETag: &etag, Location: &location},
	}, nil
}

// ListNotes implements GET /v1/notes.
func (h *Handler) ListNotes(ctx context.Context, req api.ListNotesRequestObject) (api.ListNotesResponseObject, error) {
	owner, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	res, err := h.app.Queries.List.Handle(ctx, query.ListNotes{
		OwnerID:         owner,
		Limit:           req.Params.Limit,
		Cursor:          deref(req.Params.Cursor),
		IncludeArchived: deref(req.Params.Archived),
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.Note, len(res.Items))
	for i, n := range res.Items {
		items[i] = toQueryNote(n)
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
	note, err := h.app.Queries.Get.Handle(ctx, query.GetNote{
		OwnerID: owner,
		NoteID:  ids.ID(req.Id),
	})
	if err != nil {
		return nil, err
	}
	etag := httpx.ETag(note.Version)
	return api.GetNote200JSONResponse{Body: toQueryNote(note), Headers: api.GetNote200ResponseHeaders{ETag: &etag}}, nil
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
	if ifVersion == nil {
		return nil, errs.ErrPreconditionRequired
	}
	note, err := h.app.Commands.Update.Handle(ctx, command.UpdateNote{
		ActorID:   actor,
		NoteID:    ids.ID(req.Id),
		Title:     req.Body.Title,
		Body:      deref(req.Body.Body),
		IfVersion: *ifVersion,
	})
	if err != nil {
		return nil, err
	}
	etag := httpx.ETag(note.Version)
	return api.UpdateNote200JSONResponse{Body: toCommandNote(note), Headers: api.UpdateNote200ResponseHeaders{ETag: &etag}}, nil
}

// ArchiveNote implements POST /v1/notes/{id}/archive.
func (h *Handler) ArchiveNote(ctx context.Context, req api.ArchiveNoteRequestObject) (api.ArchiveNoteResponseObject, error) {
	actor, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.app.Commands.Archive.Handle(ctx, command.ArchiveNote{
		ActorID: actor,
		NoteID:  ids.ID(req.Id),
	}); err != nil {
		return nil, err
	}
	return api.ArchiveNote204Response{}, nil
}

func toCommandNote(n command.NoteView) api.Note {
	return api.Note{
		Id:         openapi_types.UUID(n.ID),
		Title:      n.Title,
		Body:       n.Body,
		Archived:   n.Archived,
		ArchivedAt: n.ArchivedAt,
		CreatedAt:  n.CreatedAt,
		UpdatedAt:  n.UpdatedAt,
		Version:    n.Version,
	}
}

func toQueryNote(n query.NoteView) api.Note {
	return api.Note{
		Id:         openapi_types.UUID(n.ID),
		Title:      n.Title,
		Body:       n.Body,
		Archived:   n.Archived,
		ArchivedAt: n.ArchivedAt,
		CreatedAt:  n.CreatedAt,
		UpdatedAt:  n.UpdatedAt,
		Version:    n.Version,
	}
}
