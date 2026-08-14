FROM golang:1.25-alpine AS build
WORKDIR /src

COPY go.mod ./
RUN go mod download

COPY . ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/mood-news ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates \
  && adduser -D -H -u 10001 appuser

WORKDIR /app
COPY --from=build --chown=appuser:appuser /out/mood-news ./mood-news
COPY --from=build --chown=appuser:appuser /src/data ./data

USER appuser
EXPOSE 8080

ENTRYPOINT ["/app/mood-news"]
