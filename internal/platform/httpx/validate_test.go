package httpx_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/ids"
)

const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
security: [{bearerAuth: []}]
paths:
  /v1/things:
    post:
      operationId: CreateThing
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required: [name]
              properties:
                name: {type: string, minLength: 1}
                note: {type: [string, "null"]}
      responses: {"204": {description: ok}}
  /v1/things/{id}:
    get:
      operationId: GetThing
      parameters:
        - {name: id, in: path, required: true, schema: {type: string, format: uuid}}
      responses: {"204": {description: ok}}
  /v1/open:
    get:
      operationId: OpenThing
      security: []
      responses: {"204": {description: ok}}
components:
  securitySchemes:
    bearerAuth: {type: http, scheme: bearer}
`

type fakeAuth struct {
	user ids.ID
	err  error
}

func (f fakeAuth) Authenticate(_ context.Context, token string) (authctx.Principal, error) {
	if f.err != nil {
		return authctx.Principal{}, f.err
	}
	if token != "good" {
		return authctx.Principal{}, errs.ErrUnauthenticated
	}
	return authctx.Principal{UserID: f.user}, nil
}

// newAPI builds the real stack: holder middleware -> validator/auth -> handler.
func newAPI(t *testing.T, authn authctx.Authenticator, seen *authctx.Principal) http.Handler {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
	if err != nil {
		t.Fatalf("load spec: %v", err)
	}
	resp := httpx.NewResponder(discardLogger())
	mux := http.NewServeMux()
	ok := func(w http.ResponseWriter, r *http.Request) {
		if p, found := authctx.From(r.Context()); found && seen != nil {
			*seen = p
		}
		w.WriteHeader(http.StatusNoContent)
	}
	mux.HandleFunc("POST /v1/things", ok)
	mux.HandleFunc("GET /v1/open", ok)
	mux.HandleFunc("GET /v1/things/{id}", ok)
	return httpx.Chain(mux, httpx.MaxBody(64), authctx.Middleware(), httpx.ValidateAndAuthenticate(doc, authn, resp))
}

func call(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func problem(t *testing.T, rec *httptest.ResponseRecorder) httpx.Problem {
	t.Helper()
	var p httpx.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("not a problem body: %v: %s", err, rec.Body.String())
	}
	return p
}

func TestValidAuthenticatedRequestReachesHandlerWithPrincipal(t *testing.T) {
	t.Parallel()

	user := ids.New()
	var seen authctx.Principal
	h := newAPI(t, fakeAuth{user: user}, &seen)

	rec := call(h, http.MethodPost, "/v1/things", "good", `{"name":"x","note":null}`)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if seen.UserID != user {
		t.Fatalf("handler did not receive the authenticated principal: %+v", seen)
	}
}

func TestAnonymousCallerGets401BeforeAnyBodyValidation(t *testing.T) {
	t.Parallel()
	h := newAPI(t, fakeAuth{}, nil)

	// The body is invalid too: the caller must learn about authentication first.
	rec := call(h, http.MethodPost, "/v1/things", "", `{"wrong":true}`)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if rec.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Fatal("401 must carry WWW-Authenticate: Bearer")
	}
	if p := problem(t, rec); p.Code != errs.CodeUnauthenticated {
		t.Fatalf("code = %q", p.Code)
	}
}

func TestBadTokenIs401(t *testing.T) {
	t.Parallel()
	rec := call(newAPI(t, fakeAuth{}, nil), http.MethodPost, "/v1/things", "stale", `{"name":"x"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestInfrastructureFailureDuringAuthIs500Not401(t *testing.T) {
	t.Parallel()
	h := newAPI(t, fakeAuth{err: errors.New("db down")}, nil)

	rec := call(h, http.MethodPost, "/v1/things", "good", `{"name":"x"}`)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d: an outage must not look like bad credentials", rec.Code)
	}
}

func TestInvalidBodyIs400WithFieldDetails(t *testing.T) {
	t.Parallel()
	h := newAPI(t, fakeAuth{user: ids.New()}, nil)

	rec := call(h, http.MethodPost, "/v1/things", "good", `{"name":""}`)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	p := problem(t, rec)
	if p.Code != errs.CodeInvalidRequest || len(p.Errors) == 0 || p.Errors[0].Field != "body.name" {
		t.Fatalf("problem = %+v", p)
	}
}

func TestPublicOperationNeedsNoToken(t *testing.T) {
	t.Parallel()
	rec := call(newAPI(t, fakeAuth{}, nil), http.MethodGet, "/v1/open", "", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: operations with `security: []` must be reachable anonymously", rec.Code)
	}
}

func TestMalformedAuthorizationHeaderIs401(t *testing.T) {
	t.Parallel()
	h := newAPI(t, fakeAuth{user: ids.New()}, nil)

	for _, header := range []string{"Basic abc", "Bearer", "good", "Bearer    "} {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/things", strings.NewReader(`{"name":"x"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", header)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("Authorization %q: status = %d, want 401", header, rec.Code)
		}
	}
}

func TestRoutesOutsideTheContractAre404And405NotBadRequests(t *testing.T) {
	t.Parallel()
	h := newAPI(t, fakeAuth{user: ids.New()}, nil)

	if rec := call(h, http.MethodGet, "/v1/nope", "good", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown path: status = %d, want 404", rec.Code)
	}
	if rec := call(h, http.MethodDelete, "/v1/things", "good", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("wrong method: status = %d, want 405", rec.Code)
	}
}

// The validator reads the body before any handler does, so an oversized body
// surfaces as a validation error: it must still be a 413, not a 400.
func TestOversizedBodyIs413EvenThoughTheValidatorReadsIt(t *testing.T) {
	t.Parallel()
	h := newAPI(t, fakeAuth{user: ids.New()}, nil)

	rec := call(h, http.MethodPost, "/v1/things", "good", `{"name":"`+strings.Repeat("x", 200)+`"}`)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413: %s", rec.Code, rec.Body.String())
	}
	if p := problem(t, rec); p.Code != errs.CodeBodyTooLarge {
		t.Fatalf("code = %q", p.Code)
	}
}

func TestMethodNotAllowedListsTheAllowedMethods(t *testing.T) {
	t.Parallel()
	h := newAPI(t, fakeAuth{user: ids.New()}, nil)

	rec := call(h, http.MethodDelete, "/v1/things", "good", "")

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != "POST" {
		t.Fatalf("Allow = %q, want POST (RFC 9110 requires the header on a 405)", got)
	}
}

func TestBodyErrorsNameTheOffendingProperty(t *testing.T) {
	t.Parallel()
	h := newAPI(t, fakeAuth{user: ids.New()}, nil)

	p := problem(t, call(h, http.MethodPost, "/v1/things", "good", `{"name":""}`))

	if len(p.Errors) != 1 || p.Errors[0].Field != "body.name" {
		t.Fatalf("errors = %+v, want one error on body.name", p.Errors)
	}
}
