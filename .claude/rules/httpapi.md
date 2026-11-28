---
paths:
  - "internal/*/httpapi/**"
---

# HTTP API rules (`internal/<m>/httpapi`)

The HTTP layer. It implements the generated strict-server methods. `internal/bootstrap` combines every feature's handlers into the one generated interface and mounts it under `/v1/`; middleware and the error mapping live in `platform/httpx`.

- Mapping only: request DTO -> `<m>.<Verb>Input`, result -> response DTO. It calls the feature's `Service` and may use the feature root for types and error codes. No business rules, no SQL, no `postgres` import.
- This is the only package (with `bootstrap`) that imports `internal/gen/api`.
- Return errors; do not write responses for failures. `platform/httpx` maps `errs` kinds to RFC 9457 problems exactly once.
- The caller's identity comes from `authctx`, set by the authentication middleware. Never parse tokens here.
- Every operation is secured by default; a public operation declares `security: []` in the spec and is added to the public allowlist test.
- A growing `httpapi/` splits into files (one per resource), never into more packages.
- Test through the generated client against the real router (end-to-end tests live in `internal/bootstrap`).
