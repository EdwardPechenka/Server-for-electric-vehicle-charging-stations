FROM golang:1.26-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/gateway ./cmd/server

FROM alpine:3.21

WORKDIR /app

COPY --from=builder /out/gateway /app/gateway

EXPOSE 8080

ENTRYPOINT ["/app/gateway"]