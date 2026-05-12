# PaiSmart-Go

PaiSmart-Go is the Go backend for PaiSmart, an enterprise RAG knowledge base platform.

It supports document upload, asynchronous parsing/vectorization, hybrid retrieval, and AI chat grounded in private knowledge.

## Features

- Chunked large-file upload and merge
- Asynchronous processing via Kafka
- Text extraction via Apache Tika
- Hybrid search (semantic + keyword)
- Optional rerank for better recall precision
- JWT auth + role-based admin routes
- Multi-tenant visibility (public/org/private)
- Real-time chat over WebSocket

## Tech Stack

- Go 1.23+
- Gin, GORM
- MySQL, Redis
- Elasticsearch 8
- Kafka
- MinIO
- Apache Tika
- DashScope-compatible embedding API
- DeepSeek-compatible chat API

## Repository Layout

```text
cmd/server/main.go
configs/config.yaml
internal/
  handler/
  middleware/
  model/
  pipeline/
  repository/
  service/
pkg/
frontend/
deployments/
docs/ddl.sql
```

## Prerequisites

- Go 1.23+
- Docker and Docker Compose
- Node.js + pnpm (for frontend)

## Local Development

### 1. Start infrastructure

```bash
cd deployments
docker-compose up -d
```

### 2. Configure backend

Edit:

- `configs/config.yaml`

Set your own values for:

- MySQL/Redis/Kafka/ES/MinIO endpoints
- JWT secret
- Embedding/LLM API keys

### 3. Start backend

```bash
go run cmd/server/main.go
```

Default port: `8081`

### 4. Start frontend

```bash
cd frontend
pnpm install
pnpm run dev
```

## Common Commands

### Backend

```bash
go build -o bin/server cmd/server/main.go
go test ./...
go fmt ./...
go mod tidy
```

### Frontend

```bash
cd frontend
pnpm run dev
pnpm run build
pnpm run typecheck
pnpm run lint
```

## Core Runtime Flow

1. User uploads file chunks
2. Backend writes chunks to MinIO + metadata to DB/cache
3. Merge operation emits Kafka task
4. Processor extracts text, chunks content, embeds vectors, updates search index
5. Query retrieves relevant chunks (hybrid search + optional rerank)
6. LLM generates grounded response

## Security Notes

- Never commit real secrets into `configs/config.yaml`
- Use strong JWT secrets in production
- Restrict access to infra services in production networks

## License

Please follow your organization’s license policy for this repository.
