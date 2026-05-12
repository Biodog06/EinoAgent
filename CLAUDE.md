# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project scope

PaiSmart-Go is the Go backend for a RAG knowledge-base system. The repository also contains a Vue 3 frontend in `frontend/` and deployment assets in `deployments/`.

## Development commands

### Backend (Go)

```bash
# run backend
go run cmd/server/main.go

# build backend binary
go build -o bin/server cmd/server/main.go

# run all backend tests
go test ./...

# run tests for one package
go test ./internal/service/...

# run a single test function
go test ./internal/service/... -run TestName

# format code
go fmt ./...

# manage dependencies
go mod tidy
go mod download
```

### Frontend (Vue 3)

```bash
cd frontend

# install deps
pnpm install

# dev server (test mode)
pnpm run dev

# dev server (prod mode)
pnpm run dev:prod

# build
pnpm run build
pnpm run build:test

# checks
pnpm run typecheck
pnpm run lint
```

### Infrastructure

```bash
cd deployments

# start all dependencies
docker-compose up -d

# stop all dependencies
docker-compose down

# inspect service logs
docker-compose logs -f <service_name>
```

## Runtime architecture (big picture)

### 1) Composition root and dependency graph

`cmd/server/main.go` is the composition root. It wires the system in this order:

1. Config load (`internal/config` + `configs/config.yaml`)
2. Infra clients (`pkg/database`, `pkg/storage`, `pkg/es`, `pkg/kafka`)
3. Repositories (`internal/repository`)
4. Services (`internal/service`)
5. Handlers (`internal/handler`)
6. Route registration + middleware (`internal/middleware`)
7. Background workers (Kafka consumer + seed import worker)

When changing behavior, follow this flow before editing:
handler -> service -> repository/infra.

### 2) Asynchronous document ingestion pipeline

The upload path is intentionally split between synchronous API and async processing:

- Upload endpoints accept/check/chunk/merge files.
- Metadata and upload state are persisted (MySQL + Redis).
- Merge enqueues a Kafka task (`file-processing`).
- `internal/pipeline` consumes tasks and runs extraction/chunking/embedding/indexing.
- Storage and retrieval state spans MinIO, MySQL, and Elasticsearch.

This decoupling is central: upload responsiveness depends on Kafka-backed async processing rather than in-request vectorization.

### 3) Retrieval and chat flow

Retrieval/chat spans multiple modules:

- Search service combines embedding-based retrieval and keyword search over Elasticsearch.
- Optional rerank is applied before final context assembly.
- Chat service drives LLM streaming responses and conversation persistence.
- WebSocket endpoints include token-based connection bootstrap (`/api/v1/chat/websocket-token` -> `/chat/:token`).

If chat quality changes, inspect search + rerank + prompt/model config together, not in isolation.

### 4) Authorization model

Access control is enforced by middleware and reused in query logic:

- JWT auth middleware attaches user identity.
- Admin middleware gates admin route group.
- Document visibility model is public/org/private; retrieval must respect the same visibility constraints.

### 5) Config-driven behavior

Most runtime behavior is configured in `configs/config.yaml`:

- server mode/port
- MySQL/Redis/Kafka/ES/MinIO/Tika endpoints
- embedding + rerank + llm settings (model/base_url/threshold/generation)
- segmenter fallback behavior

For incidents, verify config assumptions before changing code paths.

## Related repo guidance that was checked

- Existing `README.md` was incorporated for startup and workflow.
- No `.cursorrules`, `.cursor/rules/`, or `.github/copilot-instructions.md` files were found in this repository.

## Improvements made over previous CLAUDE.md

- Added single-package and single-test commands (`go test ... -run TestName`).
- Made architecture sections explicitly cross-module (composition root, async ingestion, retrieval/chat chain).
- Removed generic contributor advice and redundant sections to keep the file execution-focused.
