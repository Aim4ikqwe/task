# Mood News Grid API

Go API that imports real RSS news, persists records in JSON, creates tone rewrites through an optional OpenRouter-compatible model, and verifies protected facts before returning a generated version.

## Commands

```bash
go run ./cmd/server import
go run ./cmd/server
```

The import writes `data/news.json`. Configure an OpenRouter key by copying `.env.example` to `.env` and exporting the values in your shell before starting the server.

## Endpoints

- `GET /api/news` — stored news records
- `POST /api/refresh` — re-import RSS
- `POST /api/news/{id}/rewrite` with `{"mood":"joyful"}` — rewrite and check a record
- `GET /health` — health check
