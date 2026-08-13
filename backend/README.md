# Mood News Grid API

Go API that imports real RSS news, persists records in JSON, creates tone rewrites through an optional OpenRouter-compatible model, and verifies protected facts before returning a generated version.

## Commands

```bash
go run ./cmd/server import
go run ./cmd/server
```

The import writes `data/news.json`. Configure an OpenRouter key by copying `.env.example` to `.env`, then replace the empty value there. The server reads this local file automatically at startup; `.env` is ignored by Git.

## Endpoints

- `GET /api/news` — stored news records
- `POST /api/refresh` — re-import RSS
- `POST /api/news/{id}/rewrite` with `{"mood":"joyful"}` — rewrite and check a record
- `GET /health` — health check
