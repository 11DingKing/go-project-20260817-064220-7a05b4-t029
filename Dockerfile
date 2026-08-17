# syntax=docker/dockerfile:1.7
# Build goldpricer as a static binary. TARGETOS/TARGETARCH are supplied by
# buildx so the same Dockerfile produces amd64 and arm64 images.
ARG TARGETOS=linux
ARG TARGETARCH=amd64

FROM golang:1.26-alpine AS builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/goldpricer ./cmd/goldpricer

FROM alpine:3.20 AS runtime
RUN addgroup -S app && adduser -S app -G app
WORKDIR /app
COPY --from=builder /out/goldpricer /app/goldpricer
USER app
ENTRYPOINT ["/app/goldpricer"]
