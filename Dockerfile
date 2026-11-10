FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/workbench-service ./cmd/app
RUN CGO_ENABLED=0 go build -trimpath -o /out/workbench-migrate ./cmd/migrate

FROM alpine:latest
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=builder /out/workbench-service /app/workbench-service
COPY --from=builder /out/workbench-migrate /app/workbench-migrate
COPY --chown=65532:65532 --chmod=0400 config.yml /app/config.yml
USER 65532:65532
EXPOSE 8080
CMD ["/app/workbench-service"]
