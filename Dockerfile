FROM golang:1.23-alpine AS builder
WORKDIR /app
RUN apk add --no-cache git ca-certificates
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /bin/nexus-server ./cmd/server
RUN CGO_ENABLED=0 GOOS=linux go build -o /bin/nexus-agent ./cmd/agent
RUN CGO_ENABLED=0 GOOS=linux go build -o /bin/nexus-bot ./cmd/bot
RUN CGO_ENABLED=0 GOOS=linux go build -o /bin/nexus-seed-admin ./cmd/seed-admin

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /bin/nexus-server /usr/local/bin/nexus-server
COPY --from=builder /bin/nexus-agent /usr/local/bin/nexus-agent
COPY --from=builder /bin/nexus-bot /usr/local/bin/nexus-bot
COPY --from=builder /bin/nexus-seed-admin /usr/local/bin/nexus-seed-admin
COPY migrations ./migrations
EXPOSE 8080 9090