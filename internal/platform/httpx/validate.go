package httpx

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
	nethttpmiddleware "github.com/oapi-codegen/nethttp-middleware"

	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/errs"
)

// bearerScheme is the security scheme name declared in api/openapi.yaml.
const bearerScheme = "bearerAuth"

// ValidateAndAuthenticate enforces the OpenAPI contract on the requests that
// reach it: security requirements first (so an anonymous caller gets 401, not
// a hint about the body shape), then parameters and body.
//
// Authentication is driven by the spec itself: every operation is secured by
// the global bearerAuth requirement unless it declares `security: []`, so a
// handler can never be reachable without authentication by forgetting a check.
// Wrap only the generated routes with it; /livez, /readyz and webhooks are not
// part of the contract and must stay outside.
func ValidateAndAuthenticate(spec *openapi3.T, authn authctx.Authenticator, resp *Responder) Middleware {
	// Only used to answer 405 with the Allow header; the validator builds its own.
	router, _ := gorillamux.NewRouter(spec)
	validator := nethttpmiddleware.OapiRequestValidatorWithOptions(spec, &nethttpmiddleware.Options{
		DoNotValidateServers: true, // the template's server URL is environment-specific
		Options: openapi3filter.Options{
			AuthenticationFunc: func(ctx context.Context, in *openapi3filter.AuthenticationInput) error {
				if in.SecuritySchemeName != bearerScheme {
					return errs.ErrUnauthenticated
				}
				token, ok := bearerToken(in.RequestValidationInput.Request)
				if !ok {
					return errs.ErrUnauthenticated
				}
				principal, err := authn.Authenticate(ctx, token)
				if err != nil {
					return err
				}
				authctx.Set(ctx, principal)
				return nil
			},
		},
		ErrorHandlerWithOpts: func(_ context.Context, err error, w http.ResponseWriter, r *http.Request, _ nethttpmiddleware.ErrorHandlerOpts) {
			handleValidationError(resp, router, w, r, err)
		},
	})
	return Middleware(validator)
}

// handleValidationError answers a request the contract validator rejected.
// Security failures keep their own status (401, or 5xx for an outage); every
// other failure means the request does not match the contract: 400. (422 is
// reserved for requests that are well formed but break a business rule.)
func handleValidationError(resp *Responder, router routers.Router, w http.ResponseWriter, r *http.Request, err error) {
	// The validator buffers the body (even for the security check), so a body over
	// the MaxBody limit arrives here wrapped in whichever error read it.
	if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
		resp.Status(w, r, http.StatusRequestEntityTooLarge, errs.CodeBodyTooLarge, "request body is too large")
		return
	}

	if secErr, ok := errors.AsType[*openapi3filter.SecurityRequirementsError](err); ok {
		if len(secErr.Errors) > 0 {
			// A read failure while buffering the body is the client's problem, not an
			// authentication result.
			if _, isRequest := errors.AsType[*openapi3filter.RequestError](secErr.Errors[0]); !isRequest {
				resp.Error(w, r, secErr.Errors[0]) // unauthenticated, or an infrastructure failure
				return
			}
			resp.Status(w, r, http.StatusBadRequest, errs.CodeInvalidRequest, "request could not be read")
			return
		}
		resp.Error(w, r, errs.ErrUnauthenticated)
		return
	}

	if routeErr, ok := errors.AsType[*routers.RouteError](err); ok {
		if errors.Is(routeErr, routers.ErrMethodNotAllowed) {
			if allow := allowedMethods(router, r); allow != "" {
				w.Header().Set("Allow", allow)
			}
			resp.Status(w, r, http.StatusMethodNotAllowed, errs.CodeMethodNotAllowed, "method not allowed for this route")
			return
		}
		resp.NotFound(w, r)
		return
	}

	var fields []errs.FieldError
	if reqErr, ok := errors.AsType[*openapi3filter.RequestError](err); ok {
		if f, has := fieldFor(reqErr); has {
			fields = append(fields, f)
		}
	}
	resp.Status(w, r, http.StatusBadRequest, errs.CodeInvalidRequest, "request does not match the API contract", fields...)
}

// allowedMethods lists the methods the contract defines for the request's path.
func allowedMethods(router routers.Router, r *http.Request) string {
	if router == nil {
		return ""
	}
	var allowed []string
	for _, m := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions} {
		probe := r.Clone(r.Context())
		probe.Method = m
		if _, _, err := router.FindRoute(probe); err == nil {
			allowed = append(allowed, m)
		}
	}
	slices.Sort(allowed)
	return strings.Join(allowed, ", ")
}

func fieldFor(e *openapi3filter.RequestError) (errs.FieldError, bool) {
	var field string
	switch {
	case e.Parameter != nil:
		field = e.Parameter.Name
	case e.RequestBody != nil:
		field = "body"
		// Point at the offending property: body.title, body.items.0.name.
		if schemaErr, ok := errors.AsType[*openapi3.SchemaError](e.Err); ok {
			if path := schemaErr.JSONPointer(); len(path) > 0 {
				field += "." + strings.Join(path, ".")
			}
			if schemaErr.Reason != "" {
				e = &openapi3filter.RequestError{Parameter: e.Parameter, RequestBody: e.RequestBody, Reason: schemaErr.Reason, Err: e.Err}
			}
		}
	default:
		return errs.FieldError{}, false
	}
	reason := e.Reason
	if reason == "" {
		reason = "invalid value"
	}
	return errs.FieldError{Field: field, Code: "invalid", Message: reason}, true
}

func bearerToken(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
		return "", false
	}
	return strings.TrimSpace(token), true
}

// RequestDecodeError handles a body the strict server could not decode. The
// validator normally catches these first; this is the safety net.
func (r *Responder) RequestDecodeError(w http.ResponseWriter, req *http.Request, err error) {
	if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
		r.Status(w, req, http.StatusRequestEntityTooLarge, errs.CodeBodyTooLarge, "request body is too large")
		return
	}
	r.Status(w, req, http.StatusBadRequest, errs.CodeInvalidRequest, "request could not be decoded")
}
