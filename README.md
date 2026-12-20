# Undakit Engine

Undakit Engine is an open-source runtime for configurable business applications. It provides a DocType-centric data model, typed contracts, workflows, APIs, permissions, and registered extensions. The authoring UI is maintained separately.

Senumi Systems maintains this repository as the Engine component of Undakit.

[![GitHub](https://img.shields.io/badge/github-Senumi--Systems%2Fundakit--engine-black?logo=github)](https://github.com/Senumi-Systems/undakit-engine)

## Architecture target

Current support is governed by the capability registry and tested implementation.

## Quick Start (Docker)

```bash
# MySQL
docker run -d --name undakit -p 8000:8000 \
  -e UNDAKIT_DB_TYPE=mysql \
  -e UNDAKIT_DB_HOST=127.0.0.1 \
  -e UNDAKIT_DB_USER=root \
  -e UNDAKIT_DB_PASSWORD=yourpassword \
  -e CONSOLE_EMAIL=admin@undakit.local \
  -e CONSOLE_PASSWORD=admin123 \
  ghcr.io/senumi-systems/undakit-engine:latest

# LibSQL (remote)
docker run -d --name undakit -p 8000:8000 \
  -e UNDAKIT_DB_TYPE=libsql \
  -e DB_DSN=http://user:pass@libsql-host:8080 \
  -e CONSOLE_EMAIL=admin@undakit.local \
  -e CONSOLE_PASSWORD=admin123 \
  ghcr.io/senumi-systems/undakit-engine:latest
```

Open **http://localhost:8000/console** → create your first site. Runtime configuration is loaded from environment and persisted site metadata; application configuration is still DocType/config-pack driven rather than the RFC's full generic application-definition model.

## Local Development

```bash
git clone https://github.com/Senumi-Systems/undakit-engine.git && cd undakit-engine

# With local MySQL
docker compose up -d mysql
make dev DB_PASS=undakit123 ADMIN_PASS=undakit123

# Or with env vars directly
make build
UNDAKIT_DB_TYPE=mysql UNDAKIT_DB_HOST=127.0.0.1 UNDAKIT_DB_USER=root UNDAKIT_DB_PASSWORD=undakit123 \
  CONSOLE_EMAIL=admin@undakit.local CONSOLE_PASSWORD=undakit123 \
  ./undakit serve --port 8000
```

| Command | What it does |
|---------|-------------|
| `make build` | Build the Go binary |
| `make serve` | Build + start server |
| `make test` | Run Go tests (18 packages) |
| `make lint` | Run linters (Go + TypeScript) |
| `make fmt` | Format code |
| `make help` | Show all commands |

## Features

- **AI Chat Assistant** — floating, page-aware chat with durable transcripts, tracked runs, and catalog-backed tool execution at `/api/v1/ai/chat`. A site or enabled shared provider key is required. Marked experimental in the capability registry.
- **AI Doctype Generator** — AI-assisted draft creation for DocType YAML.
- **Config-Driven Admin** — forms, lists, filters, workflows, and page manifests are rendered from configuration, but the runtime remains DocType-centric rather than fully generic-resource-based.
- **Multi-Site** — path-based (`/s/:site/api/...`) by default, with host-based routing only for configured domains. Sites created from the console are persisted in the database.
- **Multi-Database** — MySQL is the primary self-host backend. PostgreSQL and remote LibSQL have dialect and package-level integration coverage with remaining gaps; MariaDB is not separately validated.
- **Console UI** — `/console` for system admin: create/edit sites, view health, manage all sites.
- **Self-Service Onboarding** — public site creation at `/onboard` when `UNDAKIT_CONSOLE_ONBOARDING_ENABLED=true`. Users create their own sites with admin accounts. Rate-limited (3/hr/IP).
- **Cloud-managed AI** — when connected to Undakit Cloud, workspace chat uses the provider configured by Cloud. Per-site provider keys remain available for standalone deployments.
- **Swagger/OpenAPI** — auto-generated API docs at `/api/swagger-ui`.
- **Mobile Responsive** — tables become stacked cards in the current React UI.
- **Extensibility** — trigger-based automations, a permission-gated JS runtime for document hooks and custom API methods, webhook extensions, scheduled scripts, and computed fields. Automation effects use registered Engine actions.
- **MCP Server** — Model Context Protocol server for Claude Desktop and similar tooling. Capability is experimental, and tenant tool execution is still projection-based rather than a full standalone agent runtime.
- **Go SDK + TypeScript SDK** — SDKs for integrations and extensions.
- **API Versioning** — `/api/v1/` routes exist for the supported surface.
- **Analytics** — automatic per-doctype metrics with rollups and time-series queries.

## Capability Status

The public capability registry lives in `contract.BaselineCapabilities()`. It is
the source of truth for what the current codebase supports, what remains
experimental, and what is still planned.

| Capability | Status |
|---|---|
| `contract.event_envelope` | supported |
| `contract.command_envelope` | supported |
| `contract.actor_context` | experimental |
| `provider.nats` | supported |
| `outbox.transactional` | supported |
| `auth.oidc` | supported |
| `ai.chat` | experimental |
| `ai.mcp` | experimental |
| `offline.sync` | supported |

## Current Architecture Truth

- The current engine is DocType-centric, not a fully generic resource engine.
- The current frontend is a React SPA with an embedded page-manifest runtime, not an ES-module/Franken UI runtime.
- The current kernel, contract surface, workflow runtime, and AI/MCP surfaces are real, but still evolving.
- PostgreSQL and LibSQL coverage is partial; MariaDB is not separately validated.

## Configuration

Runtime config comes from environment variables plus site metadata in the database. Application configuration still uses YAML/config packs for DocType-driven runtime state.

| Variable | Default | Description |
|----------|---------|-------------|
| `UNDAKIT_DB_TYPE` | `mysql` | `mysql`, `postgres`, or `libsql` |
| `UNDAKIT_PAYMENT_SERVICE_URL` | — | Shared integration-service base URL for `daraja` and `cashfin`; set once per Engine deployment |
| `UNDAKIT_PAYMENT_SERVICE_TOKEN` | — | Shared bearer secret for the integration service; must match its `PAYMENT_SERVICE_SHARED_TOKEN` |
| `UNDAKIT_ENGINE_CLOUD_PAYMENT_TOKEN_URL` | — | Cloud endpoint that exchanges the authenticated Undakit user and tenant for a short-lived payment-service token |
| `UNDAKIT_ENGINE_CLOUD_PAYMENT_TOKEN` | — | Engine-to-Cloud credential; match Cloud's `UNDAKIT_INTEGRATION_TOKEN` |
| `UNDAKIT_CLOUD_OIDC_ISSUER` | — | Undakit Cloud issuer used for sign-in identity linking and token delegation |
| `UNDAKIT_DB_HOST` | `127.0.0.1` | DB host (or HTTP URL for LibSQL) |
| `UNDAKIT_DB_USER` | — | DB user |
| `UNDAKIT_DB_PASSWORD` | — | DB password |
| `DB_DSN` | — | Full connection string (overrides host/user/password) |
| `UNDAKIT_HTTP_PORT` | `8000` | Server port |
| `CONSOLE_EMAIL` | `admin@undakit.local` | Console admin email |
| `CONSOLE_PASSWORD` | `undakit123` | Console admin password |
| `UNDAKIT_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `UNDAKIT_SESSION_HOURS` | `72` | Session lifetime in hours |
| `UNDAKIT_HOST` | — | Public app hostname (e.g., `app.undakit.mradiafrica.com`) |
| `UNDAKIT_CLOUD_AI_GATEWAY_URL` | — | Private Undakit Cloud AI gateway base URL (for example `http://127.0.0.1:8081/internal/engine/ai`) |
| `UNDAKIT_INTEGRATION_TOKEN` | — | The one secret shared with Cloud (same value in both); used by the AI gateway, management API, reload, sign-in handoff, pack downloads and events |
| `UNDAKIT_CLOUD_AI_GATEWAY_MODEL` | `cloud-managed` | Model label sent to Cloud; Cloud selects the actual provider model |
| `UNDAKIT_SCRIPTS_ENABLED` | `false` | Enable JS script engine for extensions |
| `UNDAKIT_OUTBOX` | `true` | Enable transactional kernel events; set `false` only if reports and event-driven integrations are intentionally disabled |
| `UNDAKIT_NATS_STREAM_MAX_BYTES` | `1073741824` | Maximum bytes retained by the JetStream event stream (1 GiB default; requires NATS) |
| `UNDAKIT_NATS_STREAM_MAX_MESSAGES` | `1000000` | Maximum messages retained by the JetStream event stream (requires NATS) |
| `UNDAKIT_NATS_SUBJECT_PREFIX` | `undakit` | Event subject tree `<prefix>.>` captured by the event stream (requires NATS) |
| `UNDAKIT_NATS_DEAD_LETTER` | `<prefix>_deadletter` | Literal subject where exhausted deliveries are stored. The event stream captures it, but it must lie outside every consumer filter (the default consumer filter is `<prefix>.>`); startup rejects a subject the consumer filter matches. Before this default, it was `undakit.deadletter` (requires NATS) |
| `UNDAKIT_DB_PORT` | `3306` | Database port (MySQL) |
| `UNDAKIT_SCRIPTS_HTTP_ALLOWLIST` | — | Comma-separated domains allowed for script HTTP requests |
| `UNDAKIT_LOG_FORMAT` | `text` | Log format: `text` or `json` |
| `UNDAKIT_CSRF_SECURE` | `true` | Set secure flag on CSRF cookies |
| `UNDAKIT_RATE_LIMIT` | `100` | Max requests per minute per IP |
| `UNDAKIT_RATE_BURST` | `200` | Rate limiter burst allowance |
| `UNDAKIT_CONSOLE_ONBOARDING_ENABLED` | `false` | Enable public console onboarding at `/onboard` |

The shared payment URL is infrastructure configuration. For Cloud-backed auth,
set `UNDAKIT_ENGINE_CLOUD_PAYMENT_TOKEN_URL` and `UNDAKIT_ENGINE_CLOUD_PAYMENT_TOKEN`;
Undakit exchanges the active user and tenant with Cloud using the Engine-to-Cloud
credential, then sends
Cloud's short-lived signed token to integration-server. Configure the service
with the Cloud OIDC issuer so it can verify the token and scope payment state
to its signed tenant claim. `UNDAKIT_PAYMENT_SERVICE_TOKEN` remains available as
a compatibility mode.

Use the `UNDAKIT_*` names shown above. The Engine reads these canonical names directly and does not promote alternate brand prefixes.

## SDK Quick Start

Add Undakit to your Go project:

```go
import "github.com/senumi-systems/undakit-engine/sdk"

func main() {
    client := sdk.NewClient(sdk.Config{
        BaseURL: "http://localhost:8000/api/v1",
        APIKey: "your-api-key",
    })
    // List documents
    docs, err := client.GetList("Customer", map[string]string{})
    // Get single document
    doc, err := client.GetDoc("Customer", "CUST-0001")
    // Create document
    err := client.Insert("Customer", map[string]any{"name": "Acme Corp"})
}
```

Or in TypeScript:

```typescript
import { UndakitClient } from "@undakit/sdk"

const client = new UndakitClient({
  baseURL: "/api/v1",
  csrfToken: await getCSRFToken(),
})
// List documents
const customers = await client.getList("Customer", {})
// Get single document
const customer = await client.getDoc("Customer", "CUST-0001")
// Create document
await client.insert("Customer", { name: "Acme Corp" })
```

## Multi-Site

```
http://host/s/airtime/api/v1/...     → Airtime API (path-based, no DNS needed)
http://host/s/fieldwork/api/v1/...   → Fieldwork API
http://host/console                  → System console API
```

Sites created via console are persisted in `_undakit_site_registry` for startup discovery, and still keep tenant-local config history in `_undakit_config_version`. They survive container redeploys and can be hot-added immediately after onboarding.

For path-based access, set `UNDAKIT_HOST` to the public app hostname. That host is allowed for session and cookie flow, while tenant routing stays on `/s/:site/...` until you add real tenant domains.

## Administrator Panel

Ten admin views — all config-driven, all mobile-responsive:

- **DocTypes** — visual form builder + live YAML preview
- **Permissions** — role × doctype matrix, inline editing
- **Automations** — record-triggered workflows and status transitions
- **Versions** — config version history, diff, rollback
- **Users** — CRUD, roles, enable/disable, password reset
- **Scripts** — JS script editor, test runner, console logs
- **Extensions** — webhook endpoints, custom API methods, event hooks
- **Secrets** — AI provider keys (encrypted at rest, AES-256-GCM)
- **Analytics** — auto-generated metrics, daily/monthly rollups, time-series charts
- **API Docs** — Swagger UI at `/api/swagger-ui`

## Documentation

| Document | What it covers |
|---|---|
| [CLAUDE.md](CLAUDE.md) | Agent rules, build & run, code quality |
| [docs/architecture/engine-overview.md](docs/architecture/engine-overview.md) | Architecture guide and package map |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Development workflow, project structure, PR guidelines |
| [skills/create-config.md](skills/create-config.md) | YAML config reference — doctypes, fields, permissions, roles; Engine v2 workflow JSON and Automations UI |

## Tech Stack

| Layer | Technology |
|---|---|
| **Language** | Go 1.25 |
| **HTTP** | Gin, net/http |
| **Database** | MySQL 8.0, MariaDB, LibSQL (remote HTTP) |
| **AI / LLM** | OpenAI, DeepSeek V4, Anthropic Claude |
| **Frontend** | Separate repository (undakit-ui / Studio): React 19, TanStack Router/Query/Table/Form, Tailwind CSS v4 |
| **State** | Zustand, TanStack Query |
| **Delivery** | Single API-only binary, ~30MB, pure Go, no CGO. The UI is deployed separately |

## Docker

```
docker pull ghcr.io/senumi-systems/undakit-engine:latest
```

Pure Go, no CGO, ~30MB. Supports MySQL + LibSQL. Version injected at build time — check with `curl /api/v1/ping`.
