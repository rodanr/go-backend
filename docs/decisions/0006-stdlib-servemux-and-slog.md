# 0006 Standard-library ServeMux and slog

- Status: accepted
- Date: 2026-11-18

## Context

Fewer dependencies and idiomatic code.

## Decision

Routing uses the standard library `http.ServeMux` (method and path patterns, Go 1.22+), selected through oapi-codegen's std-http-server mode. Middleware are plain `func(http.Handler) http.Handler` composed by a small `Chain`. Logging is `log/slog` only (JSON in production, `*Context` calls, request id attached through the context). The Step 2 spike verifies ServeMux with the strict server and request validation; chi is the prepared fallback because the router sits behind generated code.

## Consequences

No route grouping helper; we compose middleware ourselves (small, tested). Access logs use the matched route pattern, never raw paths.

## Alternatives considered

chi (mature, one more dependency), zap/zerolog (faster but unnecessary).
