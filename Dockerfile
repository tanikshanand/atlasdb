# Build Stage
FROM golang:1.22-alpine AS builder

WORKDIR /app

# Copy dependency files
COPY go.mod ./
RUN go mod download

# Copy source tree
COPY . .

# Compile statically linked binary
RUN CGO_ENABLED=0 GOOS=linux go build -o /app/bin/atlasdb ./cmd/atlasdb

# Runner Stage
FROM alpine:3.19

RUN apk add --no-cache libc6-compat ca-certificates

WORKDIR /app

COPY --from=builder /app/bin/atlasdb /usr/local/bin/atlasdb
COPY --from=builder /app/configs/atlasdb.yaml /app/configs/atlasdb.yaml

EXPOSE 8080 9091

ENTRYPOINT ["atlasdb"]
CMD ["start", "--config", "/app/configs/atlasdb.yaml"]
