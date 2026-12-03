# Contributing

Thanks for your interest. Issues and pull requests are welcome.

## Workflow
1. Open an issue first for anything bigger than a bug fix, so we agree on the approach.
2. `make test` must pass (tests run with `-race`), and `go vet ./...` must be clean.
3. New behavior comes with a test that fails without it.
4. A change that alters a design decision updates or adds an ADR in `docs/adr/`.

## Principles
- Standard library first. A new dependency needs a reason in the PR description.
- Metric labels come from config, never from request input ([ADR 0006](docs/adr/0006-bounded-metric-cardinality.md)).
- Errors returned to clients keep the OpenAI error shape, so SDKs surface them correctly.
