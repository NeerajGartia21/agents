# LLM Inference Logging & Ingestion System (Go)

This is a small end-to-end system, written in Go, that does two things at once.
It runs a multi-turn chatbot, and behind the scenes it quietly records what
every model call actually did — how long it took, how many tokens it burned,
which provider and model answered, whether it succeeded, plus a short preview of
the text going in and out. That data gets shipped off to an ingestion pipeline
almost immediately and lands in a database. Conversations and logs live in two
separate databases, and there's a live dashboard sitting on top of the metrics.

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
                       └───────────────┘  └────────────┘         └────┬─────┘
                                                                      │ write
                                          ┌────────────┐  reads       ▼
                                          │  Grafana   │ ◄─────── ┌──────────┐
                                          │ dashboard  │          │ logs DB  │
                                          └────────────┘          └──────────┘
```

The whole thing is two services, and each one owns its own database. The
**chatbot** keeps conversations and messages. The **ingestion** service keeps
inference logs. There's not much magic in the dependency list either — it's the
standard library plus two small drivers: a pure-Go SQLite driver
(`modernc.org/sqlite`) and the Postgres driver (`github.com/lib/pq`).

---

## Quick start

### Option A — Docker (one command)
```bash
cp .env.example .env        # optional: add real API keys (see below)
docker compose up --build
```
- Chat UI:  http://localhost:8000
- Metrics dashboard (Grafana):  http://localhost:3000  (login `admin` / `admin`)

Postgres spins up automatically, and both databases and their tables get
provisioned on the first boot by `deploy/postgres-init`. You don't need an API
key to try it — the built-in `mock` provider works right away.

### Option B — Local (SQLite, two terminals)
There are no in-code migrations here, so you create the local databases once
from the schema files. It's safe to run this again anytime:
```bash
go mod download
./scripts/init-db.sh          # creates conversations.db + logs.db
```
Then start the two services:
```bash
# Terminal 1 — ingestion (:8001)
go run ./cmd/ingestion

# Terminal 2 — chatbot (:8000)
INGESTION_URL=http://localhost:8001 PORT=8000 go run ./cmd/chatbot
```
Open http://localhost:8000. Want a clean slate? Delete the `.db` files and run
`./scripts/init-db.sh` again.

### Providing API keys / real providers
Keys come from the environment, or a local `.env` that's gitignored. Don't
commit them. `docker-compose.yml` pulls them in with `${OPENAI_API_KEY:-}`.
```bash
# .env
DEFAULT_PROVIDER=openai
DEFAULT_MODEL=gpt-4.1-mini
OPENAI_API_KEY=sk-...
```
Supported providers are `mock`, `openai`, `anthropic`, and `gemini`. Pick the
model — and its provider — live from the dropdown in the UI header. If you
choose a provider whose key isn't set, the UI just tells you so with a toast and
nudges you toward the Gemini models.

---

## Deploying to Render

There's a [`render.yaml`](render.yaml) Blueprint that has Render build the image
straight from the Dockerfile and stand up both services plus a Postgres
database.

1. Push the repo to GitHub, then in Render: **New → Blueprint** and pick it.
2. When it asks, paste any provider API key(s). Skip this for the `mock` provider.
3. Provision the schema once — remember, no in-code migrations. Grab the
   database's *external* connection string from the Render dashboard and run:
   ```bash
   psql "$EXTERNAL_DATABASE_URL" -f deploy/schema/conversations.sql
   psql "$EXTERNAL_DATABASE_URL" -f deploy/schema/logs.sql
   ```
4. Kick off a redeploy and open the chatbot's `onrender.com` URL.

A few notes on how the Blueprint wires things up, since Render doesn't do
variable interpolation:
- The chatbot talks to ingestion over its public URL (`RENDER_EXTERNAL_URL`).
  Free web services can't take private-network traffic.
- `DASHBOARD_BASE_URL` points at the Grafana service; the chatbot uses it for
  the dashboard link in the UI. That's exactly why the link is configurable
  rather than hardcoded.
- Both DB URLs point at one Postgres instance — the tables don't collide. Want
  real isolation? Add a second instance and repoint `LOGS_DATABASE_URL`.
- To lock the ingestion API down, move it to a paid private service (`pserv`)
  and switch `INGESTION_URL` to its private address.

---

## Architecture overview

Two small services. Each one does a single job.

### 1. Chatbot service (`cmd/chatbot`, `internal/chatbot`)
- Serves the chat UI and streams responses back over SSE. Streaming is the only
  format the UI uses, though a plain non-streaming `POST /api/chat` still exists
  for programmatic use.
- It owns the conversations database. It writes each turn and answers the
  list / open / cancel endpoints itself — no round-trip to ingestion.
- It holds a short slice of context in memory (the last N turns) and reloads the
  full history from its database whenever you open or resume a conversation.
- Every model call goes through the auto-instrumenting SDK, and the request
  context is threaded all the way down so a client cancel actually stops the
  call.

### 2. SDK / wrapper (`internal/sdk`)
This is the heart of the logging strategy, and the point is that it's
auto-instrumenting. Callers just reach for `Client.Chat` or `Client.Stream`, and
every call automatically gets:
- timed for latency,
- measured for token usage,
- PII-redacted,
- packed into an inference log and shipped to ingestion in a goroutine, so it
  never blocks the chat or breaks it.

Providers hide behind a tiny `Provider` interface with context-aware `Generate`
and `Stream` methods. Adding a new vendor is a new type plus one line in
`GetProvider`. Cancelled requests get their own `cancelled` status so they don't
look like failures.

### 3. Ingestion service (`cmd/ingestion`, `internal/ingestion`)
- Logs only. `POST /logs` decodes and validates the payload, drops it onto a
  buffered channel, and returns `202` right away.
- A background worker goroutine drains that channel and writes to the logs
  database. That's the trick that keeps request handling separate from DB writes.
- Metrics get visualised in Grafana, which is provisioned through docker compose
  and queries the `inference_logs` table directly — latency, p95, error rate,
  throughput, tokens, per-provider breakdowns. Ingestion never stores or serves
  conversations; those belong to the chatbot.

### 4. Databases (`internal/dbdriver`)
Two separate databases through plain `database/sql`. They're portable between
SQLite (the local default) and Postgres (used in Docker):
- **conversations DB** — owned by the chatbot (`conversations`, `messages`).
- **logs DB** — owned by ingestion (`inference_logs`).

`dbdriver` deals with opening either engine and rebinding `?` → `$N` for
Postgres. No in-code migrations: the schema lives in `deploy/schema/*.sql`, and
it's applied by `scripts/init-db.sh` locally or `deploy/postgres-init` in Docker.

---

## Schema design

Data is split across two databases, by concern.

### conversations DB (owned by the chatbot)
| Table | Purpose | Key columns |
|-------|---------|-------------|
| `conversations` | one row per chat thread/session | `id` (session id, PK), `title`, `status` (`active`/`cancelled`), `created_at`, `updated_at` |
| `messages` | the chat transcript | `id` (uuid, PK), `conversation_id`, `role`, `content`, `created_at` |

### logs DB (owned by ingestion)
| Table | Purpose | Key columns |
|-------|---------|-------------|
| `inference_logs` | one row per model call | `event_id` (PK), `conversation_id`, `provider`, `model`, `status`, `error`, `latency_ms`, `prompt/completion/total_tokens`, `request_ts`, `response_ts`, `input_preview`, `output_preview`, `created_at` |

Here's the reasoning behind the shape:
- **Chat and logs sit in separate databases.** They behave nothing alike —
  different access patterns, different lifecycles, different privacy needs. Chat
  content versus a write-heavy, append-only stream of metrics. Splitting them
  lets each one scale, get retained, and get secured on its own, and analytics
  never fights the chat for reads and writes.
- **`event_id` is the idempotency key** and also the log's primary key. The SDK
  mints a UUID per call, and ingestion inserts idempotently, so a retried log
  only lands once. That keeps us safe under at-least-once delivery.
- **The session id is the conversation primary key** and the `conversation_id`
  link in the logs. It's the natural key across both databases — nothing to
  translate.
- **Timestamps are stored as RFC3339 text.** They sort lexicographically and
  behave identically on SQLite and Postgres, so one bit of DDL covers both.
- **Logs keep previews, not full prompts.** `input_preview` and `output_preview`
  are short, redacted snippets, which keeps the logs table light and
  privacy-friendly. The full turns live in `messages`.
- **Indexes** on the foreign keys and `created_at` back the dashboard's
  time-ordered and per-conversation queries.

---

## Architecture notes

### Ingestion flow
`SDK → POST /logs → decode/validate → buffered channel → worker goroutine → DB`.
The HTTP handler never touches the database. It validates, enqueues, and returns
`202`. A single worker does the persisting. It's a small, idiomatic Go take on
an event-driven pipeline: channel in, consumer out.

### Logging strategy
Because instrumentation lives at the SDK boundary, there's no separate "remember
to log this" step. If a call goes through the client, it gets logged. Full stop.
Logs ship in a goroutine with a short timeout and fail silently on purpose — a
logging hiccup should never drag the chat down with it.

### Cancel & resume
You can cancel a streaming response mid-flight. The browser aborts the request,
that cancels the server's request context, and the context is threaded through
the SDK into the provider call — so generation genuinely stops and you don't pay
for tokens you'll throw away. A cancelled turn is discarded outright: nothing
goes into context or the database, and it's logged with `status=cancelled`.
Resume just restarts the same request from scratch, which stays clean precisely
because the cancelled turn left no state lying around.

### Scaling considerations
- **Stateless services** scale sideways behind a load balancer.
- **Swap the channel for a broker.** The buffered channel is a drop-in seam.
  Replace it with Kafka, Redis Streams, or NATS and you get durability,
  buffering, and multiple consumers without touching the SDK.
- **Independent databases.** Conversations and logs are already split, so each
  can scale alone. The write-heavy logs DB can move to a time-series/OLAP or
  NoSQL engine without the chatbot ever noticing.
- **Batch writes.** The worker can batch-insert once load picks up.
- **Move context to Redis.** Conversational context is in-memory today. A shared
  store lets many chatbot replicas serve the same session.
- **Partition and roll up.** `inference_logs` grows fastest, so partition it by
  time and precompute rollups for the dashboard instead of scanning rows.

### Failure handling assumptions
- **Log delivery is at-least-once, best-effort.** Ingestion is idempotent on
  `event_id`, so retries are fine. A dropped log costs you telemetry, not chat.
- **Provider errors are captured, not swallowed.** Failed calls get logged with
  `status=error` and the message, then surfaced to the user.
- **Cancellation is first-class.** A client abort stops generation through
  context and gets logged as `cancelled`, not an error, and the partial turn is
  discarded.
- **Ingestion down doesn't mean chat down.** Shipping is isolated in a goroutine.
- **The worker is resilient.** A bad event gets logged and skipped. It can't
  crash the worker or block the channel, which is buffered anyway.

---

## Tradeoffs made
- **Buffered channel + worker goroutine instead of Kafka/Redis.** Way easier to
  run and demo. The cost is durability if the process dies. It's built as a
  clean seam so you can swap it later.
- **No in-code migrations.** The schema is provisioned externally — SQL files
  plus `scripts/init-db.sh` locally, `deploy/postgres-init` in Docker. That
  keeps the services simple and the schema explicit, but you do have to create
  the local databases once before the first run (and again if you delete the
  `.db` files).
- **Redaction happens on write and gets persisted** — we store the redacted
  text. That guarantees raw PII never reaches a database, but it also means a
  resumed conversation shows redacted content. A production build might store
  encrypted originals with scoped access instead.
- **In-memory conversational context** keeps the chatbot simple and quick, but
  it's per-process. The full history is always recoverable from the DB on resume.
- **Streaming token usage is estimated.** Providers rarely hand back usage while
  streaming, so streamed token counts are approximate.
- **Markdown is rendered client-side via CDN** (`marked` + `DOMPurify`), so the
  browser needs internet for formatting. The services themselves run offline
  just fine with the mock provider.
- **SQLite runs on a single connection** (`SetMaxOpenConns(1)`) to dodge lock
  contention, and the conversation list uses one JOIN query rather than nested
  queries so it never deadlocks on that lone connection. Postgres has no such
  limit.

## What I'd improve with more time
- For now there is no authentication and a random UUID is generated on client side and used as UserID. A authentication system can be added.
- A durable broker (Kafka or Redis Streams) plus a persistent local buffer in
  the SDK, for guaranteed delivery and retries.
- Pagination for the conversation list and message fetch (keyset or `LIMIT`),
  plus a denormalized `message_count` so the list endpoint scales without a JOIN.
- Moving inference logs to a NoSQL or purpose-built store. Logs are append-only,
  schema-flexible, and write-heavy, so a document store (MongoDB), a wide-column
  store (Cassandra), or a time-series/OLAP engine (ClickHouse, Elasticsearch)
  would handle the writes and analytics better than a relational table. The two
  DBs are already decoupled, so only the ingestion store layer would change.
- A proper observability stack: Prometheus for metrics and Loki for logs, so the
  dashboard reads from a real time-series backend instead of querying the logs
  table directly — with partitioning and rollups behind it.
- Redis-backed shared context and proper auth on every endpoint.
- Configurable, structured PII detection with a policy per field.
- Tests — unit plus an end-to-end ingestion test — and CI.
- Kubernetes manifests or a Helm chart for the self-hosted deployment.
