---
paths:
  - "api/**"
---

# OpenAPI rules

- `api/openapi.yaml` is the contract and the source of truth; handlers follow it, never the reverse. After editing, run `make gen` and let compile errors list what to implement.
- Layout: `paths/<feature>.yaml`, `schemas/`, `responses.yaml`. One tag per feature; `operationId` is `VerbNoun` (`CreateNote`) and becomes the Go method and the log/span name.
- All paths live under `/v1`. Evolve additively; a breaking change fails the oasdiff CI job and needs the `breaking-api` label and an ADR.
- Errors are `application/problem+json` with a stable `code`; reuse the shared `Problem` response.
- Security: global `bearerAuth`; a public operation sets `security: []` explicitly and is added to the allowlist test.
- Lists use keyset pagination: `limit`, opaque `cursor`, response `next_cursor`. Mutations that can race return and accept `ETag` / `If-Match`.
- Do not hand-edit `api/bundled.yaml` or `internal/gen/**`.
