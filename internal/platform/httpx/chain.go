// Package httpx is the HTTP edge: middleware, error responses and the helpers
// that wire generated handlers to net/http. It knows nothing about business
// features.
//
// Middleware are plain func(http.Handler) http.Handler values, one small file
// each, composed with Chain. There is no framework.
package httpx

import (
	"net/http"
	"slices"
)

// Middleware wraps a handler.
type Middleware func(http.Handler) http.Handler

// Chain wraps h so that the first middleware listed is the outermost one:
// Chain(h, a, b) runs a, then b, then h.
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for _, mw := range slices.Backward(mws) {
		h = mw(h)
	}
	return h
}
