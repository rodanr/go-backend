---
paths:
  - "internal/*/handler/**"
---

# Handler rules (`internal/<m>/handler`)

The HTTP layer. It implements the generated strict-server methods.

- Mapping only: request DTO -> `service.<Verb>Input`, result -> response DTO. It calls `internal/<m>/service` and may use the entity package for types and error codes. No business rules, no SQL, no `repository` import.
- This is the only package (with `bootstrap`) that imports `internal/gen/api`.
- Return errors; do not write responses for failures. `platform/httpx` maps `errs` kinds to RFC 9457 problems exactly once.
- The caller's identity comes from `authctx`, set by the authentication middleware. Never parse tokens here.
- Every operation is secured by default; a public operation declares `security: []` in the spec and is added to the public allowlist test.
- Test through the generated client against the real router (end-to-end tests live in `internal/bootstrap`).
