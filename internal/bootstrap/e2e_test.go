package bootstrap_test

// End-to-end tests: the real router, middleware, validator, handlers, services
// and Postgres, driven through the generated client. Every response is also
// validated against the OpenAPI spec, so the spec cannot drift from behaviour.

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
	"github.com/jackc/pgx/v5/pgxpool"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"example.com/go-backend/internal/bootstrap"
	"example.com/go-backend/internal/gen/api"
	"example.com/go-backend/internal/gen/apiclient"
	"example.com/go-backend/internal/infra/smtp"
	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/testutil"
)

// contractTransport validates every response against the OpenAPI document.
type contractTransport struct {
	t      *testing.T
	router routers.Router
	next   http.RoundTripper
}

func (c contractTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := c.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))

	route, pathParams, err := c.router.FindRoute(req)
	if err != nil {
		c.t.Errorf("response for %s %s: route not in the spec: %v", req.Method, req.URL.Path, err)
		return resp, nil
	}
	err = openapi3filter.ValidateResponse(req.Context(), &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{
			Request: req, PathParams: pathParams, Route: route,
			Options: &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc},
		},
		// Without this, kin-openapi silently accepts status codes the spec never declared.
		Options: &openapi3filter.Options{IncludeResponseStatus: true},
		Status:  resp.StatusCode,
		Header:  resp.Header,
		Body:    io.NopCloser(bytes.NewReader(body)),
	})
	if err != nil {
		c.t.Errorf("response for %s %s (%d) violates the OpenAPI contract: %v\nbody: %s", req.Method, req.URL.Path, resp.StatusCode, err, body)
	}
	return resp, nil
}

type env struct {
	t      *testing.T
	server *httptest.Server
	router routers.Router
	admin  *bootstrap.Admin
	pool   *pgxpool.Pool
	mail   *smtp.Fake
	// tokens maps the friendly names tests use ("alice-token") to the real
	// access tokens issued by signing in through the API.
	tokens map[string]string
}

const testPassword = "correct horse battery staple"

func newEnv(t *testing.T) *env { return newEnvWith(t, nil, false) }

// newJobsEnv is newEnvWith plus running background workers and a fake mail
// sender, for tests that follow an effect through the job queue.
func newJobsEnv(t *testing.T, vars map[string]string) *env {
	t.Helper()
	return newEnvWith(t, vars, true, withWorkers)
}

// withWorkers makes the job runner poll quickly; pass it with workers=true.
var withWorkers = bootstrap.WithJobPollInterval(200 * time.Millisecond)

// newEnvWith starts the real application against a fresh database. alice and bob
// are created through the admin path and signed in through the real API, so
// every notes test exercises the real identity feature.
func newEnvWith(t *testing.T, extra map[string]string, workers bool, opts ...bootstrap.Option) *env {
	t.Helper()
	vars := map[string]string{"APP_ENV": "development", "DATABASE_URL": "postgres://app:app@localhost:5432/app?sslmode=disable"}
	maps.Copy(vars, extra)
	cfg, err := config.LoadFrom(vars)
	if err != nil {
		t.Fatal(err)
	}
	pool := testutil.NewDB(t)
	fake := &smtp.Fake{}
	opts = append(opts, bootstrap.WithSender(fake))
	app, err := bootstrap.New(cfg, slog.New(slog.DiscardHandler), pool, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if workers {
		svc := app.Jobs()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- svc.Start(ctx) }()
		t.Cleanup(func() {
			cancel()
			stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			if err := svc.Stop(stopCtx); err != nil {
				t.Errorf("stop jobs: %v", err)
			}
			if err := <-done; err != nil {
				t.Errorf("jobs service exited with error: %v", err)
			}
		})
	}
	srv := httptest.NewServer(app.Handler())
	t.Cleanup(srv.Close)

	spec, err := api.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	spec.Servers = nil // match any host
	router, err := legacy.NewRouter(spec)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, server: srv, router: router, admin: app.Admin(), pool: pool, mail: fake, tokens: map[string]string{}}
	for _, name := range []string{"alice", "bob"} {
		e.tokens[name+"-token"] = e.signIn(name + "@example.com")
	}
	return e
}

// signIn creates a verified account through the admin path and signs it in
// through the API, returning the access token.
func (e *env) signIn(email string) string {
	e.t.Helper()
	ctx := context.Background()
	if _, err := e.admin.CreateUser(ctx, email, testPassword); err != nil {
		e.t.Fatalf("create %s: %v", email, err)
	}
	res, err := e.as("").LoginWithResponse(ctx, apiclient.LoginJSONRequestBody{Email: email, Password: &[]string{testPassword}[0]})
	if err != nil || res.JSON200 == nil {
		e.t.Fatalf("login %s: %v (status %d: %s)", email, err, res.StatusCode(), res.Body)
	}
	return res.JSON200.AccessToken
}

// as returns a client that authenticates with token ("" = anonymous).
func (e *env) as(token string) *apiclient.ClientWithResponses {
	e.t.Helper()
	opts := []apiclient.ClientOption{
		apiclient.WithHTTPClient(&http.Client{Transport: contractTransport{t: e.t, router: e.router, next: http.DefaultTransport}}),
	}
	if real, ok := e.tokens[token]; ok {
		token = real
	}
	if token != "" {
		opts = append(opts, apiclient.WithRequestEditorFn(func(_ context.Context, r *http.Request) error {
			r.Header.Set("Authorization", "Bearer "+token)
			return nil
		}))
	}
	c, err := apiclient.NewClientWithResponses(e.server.URL, opts...)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func body(s string) *string { return &s }

func (e *env) createNote(token, title string) apiclient.Note {
	e.t.Helper()
	res, err := e.as(token).CreateNoteWithResponse(context.Background(), nil, apiclient.NoteInput{Title: title, Body: body("text")})
	if err != nil || res.JSON201 == nil {
		e.t.Fatalf("create %q: %v (status %d: %s)", title, err, res.StatusCode(), res.Body)
	}
	return *res.JSON201
}

func problemCode(p *apiclient.Problem) string {
	if p == nil {
		return "<no problem body>"
	}
	return p.Code
}

func TestAnonymousRequestsAreRejected(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	res, err := e.as("").ListNotesWithResponse(context.Background(), &apiclient.ListNotesParams{})
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode() != http.StatusUnauthorized || problemCode(res.ApplicationproblemJSON401) != errs.CodeUnauthenticated {
		t.Fatalf("status %d code %s", res.StatusCode(), problemCode(res.ApplicationproblemJSON401))
	}
	if res.HTTPResponse.Header.Get("WWW-Authenticate") != "Bearer" {
		t.Fatal("missing WWW-Authenticate challenge")
	}

	bad, _ := e.as("wrong-token").ListNotesWithResponse(context.Background(), &apiclient.ListNotesParams{})
	if bad.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("unknown token status = %d", bad.StatusCode())
	}
}

func TestCreateAndGetNote(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()

	res, err := e.as("alice-token").CreateNoteWithResponse(ctx, nil, apiclient.NoteInput{Title: "  Plan the launch ", Body: body("steps")})
	if err != nil || res.JSON201 == nil {
		t.Fatalf("create: %v status=%d body=%s", err, res.StatusCode(), res.Body)
	}
	note := *res.JSON201
	if note.Title != "Plan the launch" || note.Version != 1 || note.Archived {
		t.Fatalf("note = %+v", note)
	}
	if got := res.HTTPResponse.Header.Get("ETag"); got != `"1"` {
		t.Fatalf("ETag = %q", got)
	}
	if got := res.HTTPResponse.Header.Get("Location"); got != "/v1/notes/"+note.Id.String() {
		t.Fatalf("Location = %q", got)
	}

	got, err := e.as("alice-token").GetNoteWithResponse(ctx, note.Id)
	if err != nil || got.JSON200 == nil || got.JSON200.Id != note.Id {
		t.Fatalf("get: %v %d", err, got.StatusCode())
	}
}

func TestValidationErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()

	// Shape and hard size limits are the contract's (400); what a value means is
	// the domain's (422): an empty title is a rule, not a malformed request.
	empty, _ := e.as("alice-token").CreateNoteWithResponse(ctx, nil, apiclient.NoteInput{Title: ""})
	if empty.StatusCode() != http.StatusUnprocessableEntity || problemCode(empty.ApplicationproblemJSON422) != "notes.invalid" {
		t.Fatalf("empty title: status %d: %s", empty.StatusCode(), empty.Body)
	}

	tooLong, _ := e.as("alice-token").CreateNoteWithResponse(ctx, nil, apiclient.NoteInput{Title: strings.Repeat("a", 201)})
	if tooLong.StatusCode() != http.StatusBadRequest || problemCode(tooLong.ApplicationproblemJSON400) != errs.CodeInvalidRequest {
		t.Fatalf("over the hard size limit: status %d: %s", tooLong.StatusCode(), tooLong.Body)
	}
	if errs := tooLong.ApplicationproblemJSON400.Errors; errs == nil || len(*errs) != 1 || (*errs)[0].Field != "body.title" {
		t.Fatalf("the 400 must name the property: %+v", tooLong.ApplicationproblemJSON400)
	}

	// Postgres cannot store NUL; it must be a 422, never a 500.
	nul, _ := e.as("alice-token").CreateNoteWithResponse(ctx, nil, apiclient.NoteInput{Title: "ok", Body: body("a\x00b")})
	if nul.StatusCode() != http.StatusUnprocessableEntity {
		t.Fatalf("NUL in a note: status %d: %s", nul.StatusCode(), nul.Body)
	}

	blank, _ := e.as("alice-token").CreateNoteWithResponse(ctx, nil, apiclient.NoteInput{Title: "   "})
	if blank.StatusCode() != http.StatusUnprocessableEntity || problemCode(blank.ApplicationproblemJSON422) != "notes.invalid" {
		t.Fatalf("business rule violation: status %d: %s", blank.StatusCode(), blank.Body)
	}
	if blank.ApplicationproblemJSON422.Errors == nil || len(*blank.ApplicationproblemJSON422.Errors) == 0 {
		t.Fatal("422 must list the offending fields")
	}

	badID, err := http.NewRequestWithContext(ctx, http.MethodGet, e.server.URL+"/v1/notes/not-a-uuid", nil)
	if err != nil {
		t.Fatal(err)
	}
	badID.Header.Set("Authorization", "Bearer "+e.tokens["alice-token"])
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(badID)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed id status = %d, want 400", resp.StatusCode)
	}
}

func TestNotesArePrivate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	note := e.createNote("alice-token", "secret")

	asBob, _ := e.as("bob-token").GetNoteWithResponse(ctx, note.Id)
	missing, _ := e.as("bob-token").GetNoteWithResponse(ctx, openapi_types.UUID(ids.New()))
	if asBob.StatusCode() != http.StatusNotFound || missing.StatusCode() != http.StatusNotFound {
		t.Fatalf("others' notes must look nonexistent: %d vs %d", asBob.StatusCode(), missing.StatusCode())
	}
	if problemCode(asBob.ApplicationproblemJSON404) != problemCode(missing.ApplicationproblemJSON404) {
		t.Fatal("a stranger must not be able to tell 'not yours' from 'does not exist'")
	}

	upd, _ := e.as("bob-token").UpdateNoteWithResponse(ctx, note.Id, &apiclient.UpdateNoteParams{IfMatch: body(`"1"`)}, apiclient.NoteInput{Title: "hijack"})
	arch, _ := e.as("bob-token").ArchiveNoteWithResponse(ctx, note.Id)
	if upd.StatusCode() != http.StatusNotFound || arch.StatusCode() != http.StatusNotFound {
		t.Fatalf("update/archive by a stranger: %d / %d", upd.StatusCode(), arch.StatusCode())
	}

	list, _ := e.as("bob-token").ListNotesWithResponse(ctx, &apiclient.ListNotesParams{})
	if list.JSON200 == nil || len(list.JSON200.Items) != 0 {
		t.Fatalf("bob's list must be empty: %s", list.Body)
	}
}

func TestOptimisticConcurrencyWithIfMatch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	note := e.createNote("alice-token", "v1")
	c := e.as("alice-token")

	etag := `"1"`
	ok, _ := c.UpdateNoteWithResponse(ctx, note.Id, &apiclient.UpdateNoteParams{IfMatch: &etag}, apiclient.NoteInput{Title: "v2"})
	if ok.JSON200 == nil || ok.JSON200.Version != 2 || ok.HTTPResponse.Header.Get("ETag") != `"2"` {
		t.Fatalf("matching If-Match: status %d: %s", ok.StatusCode(), ok.Body)
	}

	stale, _ := c.UpdateNoteWithResponse(ctx, note.Id, &apiclient.UpdateNoteParams{IfMatch: &etag}, apiclient.NoteInput{Title: "v3"})
	if stale.StatusCode() != http.StatusPreconditionFailed || problemCode(stale.ApplicationproblemJSON412) != errs.CodeVersionMismatch {
		t.Fatalf("stale If-Match: status %d: %s", stale.StatusCode(), stale.Body)
	}
	if got, _ := c.GetNoteWithResponse(ctx, note.Id); got.JSON200.Title != "v2" {
		t.Fatalf("a rejected update must not apply: %+v", got.JSON200)
	}

	garbage := "nonsense"
	bad, _ := c.UpdateNoteWithResponse(ctx, note.Id, &apiclient.UpdateNoteParams{IfMatch: &garbage}, apiclient.NoteInput{Title: "v4"})
	if bad.StatusCode() != http.StatusUnprocessableEntity {
		t.Fatalf("garbage If-Match status = %d", bad.StatusCode())
	}
}

func TestArchiveFlow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	note := e.createNote("alice-token", "to archive")
	c := e.as("alice-token")

	if res, _ := c.ArchiveNoteWithResponse(ctx, note.Id); res.StatusCode() != http.StatusNoContent {
		t.Fatalf("archive status = %d", res.StatusCode())
	}
	again, _ := c.ArchiveNoteWithResponse(ctx, note.Id)
	if again.StatusCode() != http.StatusConflict {
		t.Fatalf("archiving twice status = %d", again.StatusCode())
	}
	edit, _ := c.UpdateNoteWithResponse(ctx, note.Id, &apiclient.UpdateNoteParams{IfMatch: body(`"2"`)}, apiclient.NoteInput{Title: "nope"})
	if edit.StatusCode() != http.StatusConflict {
		t.Fatalf("editing an archived note status = %d", edit.StatusCode())
	}

	hidden, _ := c.ListNotesWithResponse(ctx, &apiclient.ListNotesParams{})
	if len(hidden.JSON200.Items) != 0 {
		t.Fatal("archived notes are hidden from the default list")
	}
	yes := true
	shown, _ := c.ListNotesWithResponse(ctx, &apiclient.ListNotesParams{Archived: &yes})
	if len(shown.JSON200.Items) != 1 || !shown.JSON200.Items[0].Archived || shown.JSON200.Items[0].ArchivedAt == nil {
		t.Fatalf("archived=true must include it: %s", shown.Body)
	}
}

func TestListPagination(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	for _, title := range []string{"a", "b", "c", "d", "e"} {
		e.createNote("alice-token", title)
	}
	c := e.as("alice-token")

	two := 2
	var titles []string
	var cursor *string
	for pages := 0; pages < 10; pages++ {
		res, err := c.ListNotesWithResponse(ctx, &apiclient.ListNotesParams{Limit: &two, Cursor: cursor})
		if err != nil || res.JSON200 == nil {
			t.Fatalf("list: %v %d %s", err, res.StatusCode(), res.Body)
		}
		for _, n := range res.JSON200.Items {
			titles = append(titles, n.Title)
		}
		if res.JSON200.NextCursor == nil {
			break
		}
		cursor = res.JSON200.NextCursor
	}
	if got := len(titles); got != 5 || titles[0] != "e" || titles[4] != "a" {
		t.Fatalf("titles = %v, want e..a (newest first)", titles)
	}

	junk := "garbage"
	bad, _ := c.ListNotesWithResponse(ctx, &apiclient.ListNotesParams{Cursor: &junk})
	if bad.StatusCode() != http.StatusUnprocessableEntity {
		t.Fatalf("garbage cursor status = %d", bad.StatusCode())
	}
}

// The binder's own message names Go types and echoes what was sent; clients get a
// fixed one.
func TestAMalformedPathParameterIsA400WithAFixedMessage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	res, err := e.as("alice-token").GetNoteWithResponse(context.Background(), openapi_types.UUID{})
	if err != nil || res.StatusCode() != http.StatusNotFound {
		t.Fatalf("a nil uuid is a valid uuid that does not exist: %v %d", err, res.StatusCode())
	}

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, e.server.URL+"/v1/notes/not-a-uuid-<script>", nil)
	req.Header.Set("Authorization", "Bearer "+e.tokens["alice-token"])
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), "script") || strings.Contains(string(raw), "UUID") {
		t.Fatalf("the response echoes the input or names internals: %s", raw)
	}
}

func TestOversizedBodiesAre413(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, e.server.URL+"/v1/notes",
		strings.NewReader(`{"title":"x","body":"`+strings.Repeat("a", 2<<20)+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.tokens["alice-token"])
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", resp.StatusCode)
	}
}

// A PUT replaces the whole note, so it must say which version it replaces.
func TestUpdateWithoutIfMatchIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	note := e.createNote("alice-token", "v1")

	res, _ := e.as("alice-token").UpdateNoteWithResponse(ctx, note.Id, &apiclient.UpdateNoteParams{}, apiclient.NoteInput{Title: "v2"})

	if res.StatusCode() != http.StatusPreconditionRequired || problemCode(res.ApplicationproblemJSON428) != errs.CodePreconditionRequired {
		t.Fatalf("status %d: %s", res.StatusCode(), res.Body)
	}
	if got, _ := e.as("alice-token").GetNoteWithResponse(ctx, note.Id); got.JSON200.Title != "v1" {
		t.Fatal("a refused update must not change the note")
	}
}

// A misspelt optional field used to be ignored, and an update then wiped the body.
func TestUnknownRequestPropertiesAreRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	note := e.createNote("alice-token", "keep me")

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPut, e.server.URL+"/v1/notes/"+note.Id.String(),
		strings.NewReader(`{"title":"keep me","bdoy":"typo"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", `"1"`)
	req.Header.Set("Authorization", "Bearer "+e.tokens["alice-token"])
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}
