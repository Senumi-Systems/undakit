# Contributing to Undakit

Undakit is a config-driven application engine — define your data model in YAML and get a database and a REST API. The web workspace, Android app, and TypeScript client SDK live together in the `undakit-clients` repository. We welcome contributions of all kinds.

## What You Need Installed

| Dependency | Version | Why | Install |
|-----------|---------|-----|---------|
| **Go** | 1.25+ | Engine server, CLI, ORM, schema migration | [go.dev/dl](https://go.dev/dl/) |
| **Docker** | 27+ | Runs MySQL for development | [docker.com](https://docker.com) |
| **MySQL** | 8.0 | Database engine (runs in Docker for dev) | Comes with Docker |

That's it for this repository. Docker gives you MySQL without installing it locally. The clients are maintained in one repository; each component keeps its own toolchain.

### Verify Your Setup

```bash
go version      # go1.25.0 or later
docker ps       # Docker running
```

## How Everything Works Together

### The Engine and Its Clients

This repository is the **Engine**: a single, API-only Go binary. It serves no UI files. The web workspace, Kotlin mobile app, and TypeScript client SDK are grouped in `undakit-clients`. Cloud and the public marketing website remain separate. The web and mobile clients talk to the Engine over HTTP; the SDK packages Engine client and extension APIs.

```
┌──────────────────────────────────────────────┐
│              undakit Engine binary              │
│  REST API · Auth · Kernel · Workflow · AI/MCP │
│  ORM · Schema migration · Scheduler · CLI     │
│                  (port :8000)                 │
└───────────────────────┬──────────────────────┘
                        │
              ┌─────────┴─────────┐
              │ MySQL (primary)   │
              │ PostgreSQL/LibSQL │
              │ (partial coverage)│
              └───────────────────┘

 Client repository (same Engine /api contract):
   undakit-clients/{web,mobile,sdk}  ·  undakit-cloud  ·  undakit-website
```

| Repository | What it is |
|---|---|
| `undakit-engine` (this repo) | Engine: Go module and nested `sdk/` module, `config/` packs, `contract/` wire-contract source of truth |
| `undakit-clients` | One repository: `web/` (React workspace), `mobile/` (Kotlin Android app), `sdk/` (TypeScript client and extension SDK) |
| `undakit-cloud` | Control plane: marketplace, signup, provisioning, customer portal |
| `undakit-website` | Public marketing site |

The wire contract is generated here with `go run ./contract/gen -write` and copied to the clients with `scripts/sync-contract-consumers.py` (set `UNDAKIT_PROJECTS_ROOT` to a scratch directory unless you intend to update your real sibling clones).

### Request Flow

```
Client → :8000 → Gin router
  ├── /api/auth/*      → Public sign-in routes
  ├── /api/*           → SiteGuard → permission check → Kernel/ORM → database
  ├── /api/console/*   → SystemGuard (platform console API)
  └── /s/:site/api/*   → NoRoute handler picks the site, then re-dispatches to /api/*
```

### Key Concept: Config-Driven

Undakit has **no per-entity code**. There's no `invoice.go`. Everything is generic:

1. You define a DocType in YAML (or through Studio's admin screens)
2. Undakit creates the table and builds the REST API
3. Clients render list, create and edit screens from the DocType field definitions the API returns

```
YAML / Studio  →  _undakit_doctype table  →  Registry (in-memory)
                                         →  Schema migration (CREATE TABLE)
                                         →  API endpoints (generic CRUD)
                                         →  Schema served to clients
```

## Development Workflow

### Quick Start (One Command)

```bash
make dev DB_PASS=undakit123 ADMIN_EMAIL=admin@airtime.local ADMIN_PASS=undakit123
```

This starts MySQL, builds the Go binary, sets up the `airtime.local` site with sample config, and starts the server on `:8000`.

### The Dev Loop

```bash
go build -o undakit ./cmd/undakit  # Rebuild the Go binary
./undakit serve --port 8000  # Restart the server
make restart              # Same, and kills the old server first
make test                 # Go and SDK tests
```

To see changes in a browser, run the web app from the undakit-clients repository against this Engine (`bun install && bun run dev`, which proxies `/api` to `:8000`).

### Project Structure

Laid out as a Go server project (https://go.dev/doc/modules/layout): one command, all logic in `internal/`, and only the wire contract and client SDK exported.

```
undakit/
├── cmd/
│   ├── undakit/               # The server and CLI binary (main.go only runs internal/cli)
│   └── route-inventory/    # Generates docs/architecture/route-inventory.json
├── contract/               # Public wire contract (DTOs, validators) shared with every client
│   └── gen/                # Generates contract/generated and contract/schema
├── sdk/                    # Public Go client library (separate Go module)
├── internal/
│   ├── api/                # REST handlers: CRUD, system endpoints, AI chat, OpenAPI
│   ├── auth/               # Session auth, CSRF tokens, SiteGuard, SystemGuard
│   ├── cli/                # Cobra commands (serve, setup, migrate, config, mcp, secret)
│   ├── configstore/        # Persist config to _undakit_* tables, versioning, roles/permissions
│   ├── db/                 # SQL dialect abstraction (MySQL, LibSQL, PostgreSQL)
│   ├── doctype/            # DocType, Field, Registry, permissions, expression engine
│   ├── engine/             # Process composition: startup, tenant runtime, workers
│   ├── kernel/             # Command pipeline: authorization, validation, idempotency, audit, outbox
│   ├── mcp/                # Model Context Protocol server
│   ├── net/                # SiteRouter (multi-site, path-based API routing), TLS, CORS, rate limits
│   ├── orm/                # Generic CRUD on map[string]any documents
│   ├── schema/             # Registry vs live schema diff -> DDL, migration safety tiers
│   ├── scheduler/          # Cron-style background jobs
│   ├── script/             # Sandboxed JS runtime for extensions
│   ├── site/               # Site registry, provisioning, bootstrap, config import
│   ├── workflow/           # Workflow runtime
│   └── ...                 # analytics, outbox, requests, storage, webhook, and more
├── config/                 # Config packs (YAML DocTypes, views, workflows) for POS, ERP, CRM...
├── contract-fixtures/      # Shared JSON fixtures decoded by every client
├── deploy/                 # Self-host and deployment assets
├── docs/                   # Architecture and operations documentation
├── scripts/                # Release, contract-sync, lint-ratchet and verification scripts
├── skills/                 # Claude Code skill definitions
└── tests/                  # Cross-package integration and contract tests
```

See `docs/architecture/` for the full package inventory.

### Where to Make Changes

| You want to... | Change this |
|---------------|-------------|
| Add a new API endpoint | Add the handler beside its owning API domain and register it in the appropriate route group in `internal/api/router.go` |
| Add a new field type | `internal/doctype/parser.go` — `validateFieldType`; `internal/db/dialect_*.go` — `ColumnType`; `internal/api/schema.go` — `FieldToJSONSchema`; then the renderer in undakit-clients |
| Add a new field property | `internal/doctype/doctype.go` — add to `Field` struct (yaml/json tags make it a known key automatically); `internal/configstore/store.go` — add to `_undakit_field` INSERT/SELECT + `internal/db/dialect_*.go` ALTER column; regenerate the contract if it is part of the wire types |
| Change how data is stored | `internal/configstore/store.go` — DB schema and queries; `internal/doctype/` — struct definitions |
| Add a new constraint type | `internal/doctype/validation.go` — add validation logic; then the constraint editor in undakit-clients |
| Change the wire contract | `contract/*.go`, then `go run ./contract/gen -write` and `scripts/sync-contract-consumers.py` |
| Change anything visual | The undakit-clients repository (Studio), not this one |

## Testing

```bash
go test ./...                       # All Go tests
make test                           # Go tests plus the nested sdk/ module
make check-contracts                # Generated contract and fixture checks
```

Set `UNDAKIT_UI_ROOT` to a undakit-clients checkout to also run the Engine/Studio parity tests in `internal/doctype/reference_validation_test.go`; they are skipped otherwise.

## Pull Requests

1. Keep PRs focused — one feature or fix per PR
2. Update docs if your change adds or changes behavior
3. Run `go build ./... && go vet ./... && go test ./...` before submitting
4. Describe what you changed and why in the PR description
5. Send changes through a pull request. Branch protection is a GitHub setting and may need to be enabled separately.

## Common Issues

**"Something went wrong" on save** — Check the response in the client's Network tab. Usually a validation error from the Engine with a useful message. Also check Go server logs.

**Port 8000 already in use** — Run `fuser -k 8000/tcp` or use `make restart` which handles this automatically.

**MySQL connection refused** — Run `docker compose up -d mysql` and wait ~5s for it to be ready. Password is `undakit123` for root.

**No UI at `/workspace`** — Expected: the Engine no longer serves a UI. Run the web app from the undakit-clients repository.

## Go Code Review Checklist

Use this checklist when reviewing Go code in pull requests.

### Interfaces

- [ ] Prefer 1-3 method interfaces (small, focused)
- [ ] Define interfaces at the consumption point, not the production point
- [ ] No fat interfaces — split into separate interfaces when a type has unrelated methods

### Error Handling

- [ ] Wrap errors with `%w` for unwrappable error chains
- [ ] Use sentinel errors (`var ErrNotFound = errors.New("...")`) for known error conditions
- [ ] No panic-driven control flow — use errors for expected failures

### Context & Concurrency

- [ ] `context.Context` is the first parameter in function signatures that need cancellation or deadlines
- [ ] Goroutines have a clearly defined lifecycle (known start + known stop)
- [ ] Threaded I/O uses appropriate synchronization (mutex, channel, or atomic)

### Testing

- [ ] Tests are table-driven where multiple cases share the same test logic
- [ ] Coverage is meaningful — test the error paths, not just the happy path
- [ ] `go test ./...` passes before requesting review

### Architecture

- [ ] No raw SQL in HTTP handlers — all DB access goes through the ORM or configstore
- [ ] Packages are organized by domain capability, not by layer
- [ ] No packages named `models`, `utils`, `helpers`, or `common`

## License

Undakit is licensed under the GNU Affero General Public License v3.0. By contributing, you agree that your contributions will be licensed under the same terms.
