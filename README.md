# LLM Inference Logging & Ingestion System (Go)

A lightweight, end-to-end system in **Go** that runs a multi-turn chatbot and
automatically captures inference metadata (latency, tokens, model, provider,
status, previews) for every model call, ships it to an ingestion pipeline in
near real time, and stores it — conversations and logs in separate databases —
with a live metrics dashboard.

```
┌───────────┐  chat (SSE stream)  ┌────────────┐   LLM API   ┌────────────┐
│  Browser  │ ──────────────────► │  Chatbot   │ ──────────► │  Provider  │
│    UI     │ ◄────────────────── │  service   │ ◄────────── │  mock/...  │
└───────────┘  list/open/cancel   │  + SDK     │             └────────────┘
                                  └──┬──────┬──┘
       writes conversations          │      │  ships inference log
            + messages               ▼      ▼  (goroutine, non-blocking)
                       ┌───────────────┐  ┌────────────┐ channel ┌──────────┐
                       │ conversations │  │ Ingestion  │ ──────► │  worker  │
                       │      DB       │  │  service   │ (event) │ goroutine│
                       └───────────────┘  └──────┬─────┘         └────┬─────┘
                                                  │ /stats             │ write
                                                  ▼                    ▼
                                          ┌────────────┐        ┌──────────┐
                                          │ Dashboard  │        │ logs DB  │
                                          └────────────┘        └──────────┘
```

Two services, each owning its own database: the **chatbot** stores conversations
and messages; the **ingestion** service stores inference logs. Everything is
standard library plus two small dependencies — a pure-Go SQLite driver
(`modernc.org/sqlite`) and the Postgres driver (`github.com/lib/pq`). No web
framework — just `net/http` with Go 1.22+ routing. Server web assets are
embedded via `//go:embed`; the chat UI renders Markdown via `marked` +
`DOMPurify` (CDN).

## Contents
- [Quick start](#quick-start)
- [Deploying to Render](#deploying-to-render)
- [Project layout](#project-layout)
- [Architecture overview](#architecture-overview)
- [Schema design](#schema-design)
- [Architecture notes](#architecture-notes)
- [Tradeoffs made](#tradeoffs-made)
- [What I'd improve with more time](#what-id-improve-with-more-time)
- [Feature checklist](#feature-checklist)

---

## Quick start

### Option A — Docker (one command)
```bash
cp .env.example .env        # optional: add real API keys (see below)
docker compose up --build
```
- Chat UI:  http://localhost:8000
- Metrics dashboard:  http://localhost:8001/dashboard

Postgres is used automatically, and both databases + their tables are
provisioned on first boot by `deploy/postgres-init`. Works out of the box with
the built-in `mock` provider — no API key required.

### Option B — Local (SQLite, two terminals)
There are **no in-code migrations**, so create the local databases once from the
schema files (safe to re-run):
```bash
go mod download
./scripts/init-db.sh          # creates conversations.db + logs.db
```
Then run the two services:
```bash
# Terminal 1 — ingestion (:8001)
go run ./cmd/ingestion

# Terminal 2 — chatbot (:8000)
INGESTION_URL=http://localhost:8001 PORT=8000 go run ./cmd/chatbot
```
Open http://localhost:8000. (Delete the `.db` files to reset, then re-run
`./scripts/init-db.sh`.)

### Providing API keys / real providers
Keys are read from the environment (or a local, gitignored `.env`). Never commit
them; `docker-compose.yml` interpolates them via `${OPENAI_API_KEY:-}`.
```bash
# .env
DEFAULT_PROVIDER=openai
DEFAULT_MODEL=gpt-4.1-mini
OPENAI_API_KEY=sk-...
```
Supported providers: `mock`, `openai`, `anthropic`, `gemini`. Pick the model
(and its provider) live from the dropdown in the UI header.

---

## Deploying to Render

A [`render.yaml`](render.yaml) Blueprint has Render **build the image from the
Dockerfile** and provision both services + a Postgres database.

1. Push the repo to GitHub, then in Render: **New → Blueprint** and select it.
2. When prompted, paste any provider API key(s) (skip for the `mock` provider).
3. **Provision the schema once** (there are no in-code migrations). Grab the
   database's *external* connection string from the Render dashboard and run:
   ```bash
   psql "$EXTERNAL_DATABASE_URL" -f deploy/schema/conversations.sql
   psql "$EXTERNAL_DATABASE_URL" -f deploy/schema/logs.sql
   ```
4. Trigger a redeploy. Open the chatbot's `onrender.com` URL.

How the Blueprint wires things (Render doesn't support variable interpolation):
- The chatbot reaches ingestion via its public URL (`RENDER_EXTERNAL_URL`) —
  free web services can't receive private-network traffic.
- `DASHBOARD_BASE_URL` is set to the same URL; the chatbot appends `/dashboard`
  for the UI link (which is why that link is configurable, not hardcoded).
- Both DB URLs point at one Postgres instance (tables don't collide); add a
  second instance and repoint `LOGS_DATABASE_URL` for true isolation.
- To lock down the ingestion API, move it to a paid private service (`pserv`)
  and switch `INGESTION_URL` to its private address.

---

## Project layout
```
.
├── cmd/
│   ├── chatbot/main.go        # chatbot entrypoint (:8000)
│   └── ingestion/main.go      # ingestion entrypoint (:8001)
├── internal/
│   ├── sdk/                   # auto-instrumenting LLM wrapper
│   │   ├── client.go          #   times, redacts, ships every call (ctx-aware)
│   │   ├── providers.go       #   mock / openai / anthropic / gemini
│   │   ├── redaction.go       #   PII redaction
│   │   ├── shipping.go        #   non-blocking log shipping
│   │   └── types.go
│   ├── chatbot/               # chat API + UI host (owns conversations DB)
│   │   ├── server.go          #   chat (stream), models, list/open/cancel
│   │   ├── store.go           #   conversations + messages storage
│   │   ├── context.go         #   short in-memory context window
│   │   ├── config.go
│   │   └── web/               #   embedded UI (index.html, app.js, styles.css)
│   ├── ingestion/             # ingestion service (owns logs DB)
│   │   ├── server.go          #   event queue + worker + HTTP
│   │   ├── store.go           #   inference_logs storage + stats
│   │   ├── schema.go          #   log payload
│   │   └── web/dashboard.html #   embedded metrics dashboard
│   ├── dbdriver/              # tiny SQLite/Postgres helper (open, rebind)
│   └── util/                  # UUID, time, .env loader
├── deploy/
│   ├── schema/                # conversations.sql, logs.sql (source of truth)
│   └── postgres-init/         # provisions both DBs in Docker
├── scripts/init-db.sh         # provision local SQLite DBs
├── Dockerfile, docker-compose.yml, .env.example
```

---

## Architecture overview

Two small services, one responsibility each.

### 1. Chatbot service (`cmd/chatbot`, `internal/chatbot`)
- Serves the chat UI and streams responses over SSE (streaming is the only UI
  format; a non-streaming `POST /api/chat` remains for API use).
- **Owns the conversations database** — writes each turn and serves the
  list / open / cancel endpoints directly (no proxy to ingestion).
- Keeps **short conversational context** in memory (last N turns) and reloads
  full history from its database when a conversation is opened/resumed.
- Wraps every model call in the auto-instrumenting SDK, threading the request
  context so a client cancel actually stops the LLM call.

### 2. SDK / wrapper (`internal/sdk`)
The core of the logging strategy. It is *auto-instrumenting*: callers just use
`Client.Chat` / `Client.Stream` and every call is automatically:
- timed (latency),
- measured for token usage,
- PII-redacted,
- packaged into an inference log and shipped to ingestion in a **goroutine**
  (never blocks or breaks the chat).

Providers sit behind a tiny `Provider` interface (context-aware `Generate` /
`Stream`), so adding a vendor is a new type plus one line in `GetProvider`.
Cancelled requests are recorded with a distinct `cancelled` status.

### 3. Ingestion service (`cmd/ingestion`, `internal/ingestion`)
- **Logs only.** `POST /logs` decodes + validates the payload and pushes it onto
  a **buffered channel**, returning `202` immediately.
- A background **worker goroutine** drains the channel and writes to the logs
  database. This decouples request handling from DB writes.
- Exposes `/stats` (powering the dashboard: latency, p95, error rate,
  throughput, tokens, per-provider) and serves `/dashboard`. It does **not**
  store or serve conversations — those belong to the chatbot.

### 4. Databases (`internal/dbdriver`)
Two **separate** databases via plain `database/sql`, portable between SQLite
(local default) and Postgres (Docker):
- **conversations DB** — owned by the chatbot (`conversations`, `messages`).
- **logs DB** — owned by ingestion (`inference_logs`).

`dbdriver` handles opening either engine and rebinding `?` → `$N` for Postgres.
There are **no in-code migrations**: schema lives in `deploy/schema/*.sql`
(applied by `scripts/init-db.sh` locally, or `deploy/postgres-init` in Docker).

---

## Schema design

Data is split across **two databases** by concern.

### conversations DB (owned by the chatbot)
| Table | Purpose | Key columns |
|-------|---------|-------------|
| `conversations` | one row per chat thread/session | `id` (session id, PK), `title`, `status` (`active`/`cancelled`), `created_at`, `updated_at` |
| `messages` | the chat transcript | `id` (uuid, PK), `conversation_id`, `role`, `content`, `created_at` |

### logs DB (owned by ingestion)
| Table | Purpose | Key columns |
|-------|---------|-------------|
| `inference_logs` | one row per model call | `event_id` (PK), `conversation_id`, `provider`, `model`, `status`, `error`, `latency_ms`, `prompt/completion/total_tokens`, `request_ts`, `response_ts`, `input_preview`, `output_preview`, `created_at` |

**Why this shape:**
- **Chat and logs live in separate databases.** They have very different access
  patterns, lifecycles, and privacy needs (chat content vs. write-heavy,
  append-only metrics). Splitting them lets each scale, be retained, and be
  secured independently — and analytics never contend with chat reads/writes.
- **`event_id` is the idempotency key** (and the log PK). The SDK generates a
  UUID per call; ingestion uses an idempotent insert, so a retried log is stored
  once — safe under at-least-once delivery.
- **Session id is the conversation primary key** and the `conversation_id` link
  in logs — the natural key across both databases, no translation needed.
- **Timestamps are stored as RFC3339 text**, which sorts lexicographically and
  behaves identically on SQLite and Postgres (one DDL for both).
- **Previews, not full prompts, in logs.** `input_preview` / `output_preview`
  are short, redacted snippets so the logs table stays light and
  privacy-friendly; full turns live in `messages`.
- **Indexes** on the foreign keys and `created_at` support the dashboard's
  time-ordered and per-conversation queries.

---

## Architecture notes

### Ingestion flow
`SDK → POST /logs → decode/validate → buffered channel → worker goroutine → DB`.
The HTTP handler never touches the database directly; it validates and enqueues,
then returns `202`. A single worker persists events — a small, idiomatic Go
version of an event-driven pipeline (channel → consumer).

### Logging strategy
Auto-instrumentation at the SDK boundary means there is no separate "remember to
log" step — if a call goes through the client, it is logged. Logs ship in a
goroutine with a short timeout and **fail silently**: a logging outage must
never degrade the chat.

### Cancel & resume
Streaming responses can be cancelled mid-flight. The browser aborts the request,
which cancels the server's request context; that context is threaded through the
SDK into the provider call, so generation actually stops (no wasted tokens).
A cancelled turn is **discarded** — nothing is written to context or the
database — and logged with `status=cancelled`. **Resume** simply restarts the
same request from scratch, which is clean precisely because the cancelled turn
left no state behind.

### Scaling considerations
- **Stateless services** scale horizontally behind a load balancer.
- **Swap the channel for a broker** — the buffered channel is a drop-in seam;
  replacing it with Kafka/Redis Streams/NATS gives durability, buffering, and
  multiple consumers without changing the SDK.
- **Independent databases** — conversations and logs are already split, so each
  can scale on its own; the write-heavy logs DB can move to a time-series/OLAP
  or NoSQL engine without touching the chatbot.
- **Batch writes** — the worker can batch-insert under load.
- **Move context to Redis** — conversational context is in-memory today; a
  shared store lets many chatbot replicas serve the same session.
- **Partition/rollup** — `inference_logs` grows fastest; partition by time and
  precompute rollups for the dashboard instead of scanning rows.

### Failure handling assumptions
- **Log delivery is at-least-once, best-effort.** Ingestion is idempotent via
  `event_id`, so retries are safe; a dropped log loses telemetry but not chat.
- **Provider errors are captured, not hidden** — failed calls are logged with
  `status=error` and the message, then surfaced to the user.
- **Cancellation is first-class** — a client abort stops generation via context
  and is logged as `cancelled`, not an error; the partial turn is discarded.
- **Ingestion down ≠ chat down** — shipping is isolated in a goroutine.
- **Worker resilience** — a bad event is logged and skipped; it can't crash the
  worker or block the channel (which is buffered).

---

## Tradeoffs made
- **Buffered channel + worker goroutine** instead of Kafka/Redis: far simpler to
  run and demo, at the cost of durability if the process dies. Structured as a
  clean seam so it can be swapped.
- **No in-code migrations.** Schema is provisioned externally (SQL files +
  `scripts/init-db.sh` locally, `deploy/postgres-init` in Docker). Keeps the
  services simple and the schema explicit, but the local databases must be
  created once before first run (and after deleting the `.db` files).
- **Redaction happens on write and is persisted** (we store redacted text).
  This guarantees raw PII never reaches a database, but resumed conversations
  show redacted content. A production system might store encrypted originals
  with scoped access instead.
- **In-memory conversational context** keeps the chatbot simple and fast but is
  per-process; full history is always recoverable from the DB on resume.
- **Streaming token usage is estimated** (providers rarely return usage while
  streaming), so streamed token counts are approximate.
- **Markdown is rendered client-side via CDN** (`marked` + `DOMPurify`), so the
  browser needs internet for formatting; the services themselves run offline
  with the mock provider.
- **SQLite uses a single connection** (`SetMaxOpenConns(1)`) to avoid lock
  contention; the chatbot's conversation list uses a single JOIN query rather
  than nested queries so it never deadlocks on that one connection. Postgres has
  no such limit.

## What I'd improve with more time
- Durable broker (Kafka/Redis Streams) + a persistent local buffer in the SDK
  for guaranteed delivery and retries.
- Pagination for conversation list and message fetch (keyset/`LIMIT`) plus
  denormalized `message_count` so the list endpoint scales without a JOIN.
- Move inference logs to a NoSQL / purpose-built store. Logs are append-only,
  schema-flexible, and write-heavy, so a document store (MongoDB), a wide-column
  store (Cassandra), or a time-series/OLAP engine (ClickHouse, Elasticsearch)
  would scale writes and analytics better than a relational table. The two DBs
  are already decoupled, so only the ingestion store layer would change.
- Time-series rollups / partitioning and a richer dashboard (throughput over
  time, latency histograms, per-model cost).
- Redis-backed shared context and proper auth on all endpoints.
- Configurable, structured PII detection with policy per field.
- Tests (unit + an end-to-end ingestion test) and CI.
- Kubernetes manifests / Helm chart for the self-hosted deployment.

---

## Feature checklist

**Core**
- [x] Multi-turn chatbot with short context + simple UI
- [x] Auto-instrumenting SDK/wrapper capturing model, provider, latency, tokens, timestamps, status/errors, session id, input/output previews
- [x] Near-real-time log shipping to an ingestion endpoint
- [x] Ingestion API: validate, parse, extract metadata, store
- [x] Sensible multi-table schema

**Bonus**
- [x] Multi-provider support (mock / OpenAI / Anthropic / Gemini) via a model dropdown
- [x] Streaming responses (SSE) — the default (and only) UI format
- [x] Cancel an in-flight request (stops generation) + resume (restart)
- [x] Markdown rendering of responses in the UI
- [x] Latency + throughput + error dashboard
- [x] Docker Compose one-command setup
- [x] Event-based architecture (channel + worker goroutine)
- [x] PII redaction
- [x] Frontend: list, open/resume, and cancel conversations
- [ ] Self-hosted k8s deploy (notes provided; manifests are future work)
