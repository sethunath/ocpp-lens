# One image: the UI is built first and embedded in a static binary.
FROM node:20.18-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.24-alpine AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags=-s -o /ocpp-lens ./cmd/ocpp-lens

# No shell in this image, so no HEALTHCHECK: point the orchestrator at GET /healthz.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=go /ocpp-lens /ocpp-lens
ENV LISTEN_ADDR=0.0.0.0:8080
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/ocpp-lens"]
