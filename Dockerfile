FROM golang:1.27.5-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/gateway ./cmd/mock-backend

# Runs as an unprivileged user and contains no shell.
FROM gcr.io/distroless/static-debian12:nonroot AS mock-backend
COPY --from=builder /out/mock-backend /mock-backend
ENTRYPOINT ["/mock-backend"]

# The last stage is what a plain "docker build ." produces.
FROM gcr.io/distroless/static-debian12:nonroot AS gateway
COPY --from=builder /out/gateway /gateway
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s CMD ["/gateway", "healthcheck"]
ENTRYPOINT ["/gateway"]
