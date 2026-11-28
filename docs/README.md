# Documentation

Welcome. These pages explain how the template is put together and how to work in it. You do not need to read them all; this is a suggested path.

## Start here

1. **[request-walkthrough.md](request-walkthrough.md)**: follow one request from the API spec to the database. If you only read one page, read this.
2. **[architecture.md](architecture.md)**: the shape of a feature, the "where do I write what" table, how features work together and how data is written safely.
3. **[adding-a-feature.md](adding-a-feature.md)**: add a new feature, step by step.

## Conventions

- **[modelling.md](modelling.md)**: for complex logic: value objects, aggregates with children, domain services and policies.
- **[api.md](api.md)**: versioning, errors, pagination and other HTTP rules.
- **[data.md](data.md)**: how the database is designed and used.
- **[testing.md](testing.md)**: how to test, and which check catches which mistake.
- **[platform.md](platform.md)**: the shared packages, grouped by purpose.

## Running it for real

- **[security.md](security.md)**: what is protected, and the known limits.
- **[production-checklist.md](production-checklist.md)**: a list to go through before your first deploy.
- **[deploy.md](deploy.md)**: roles, configuration and rollout.

## Going further

- **[extending.md](extending.md)**: recipes for things the template does not include (tracing, OAuth, CORS and more).
- **[decisions/](decisions/README.md)**: why things are the way they are.
- **[glossary.md](glossary.md)**: plain-language meanings for terms used here.
