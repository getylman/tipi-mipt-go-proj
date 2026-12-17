FROM golang:1.25.3-alpine AS builder
WORKDIR /app
ENV GOWORK=off
COPY shared/ ./shared/
COPY ingestion/ ./ingestion/
WORKDIR /app/ingestion
RUN go mod download
RUN CGO_ENABLED=0 go build -o /bin/ingestion ./cmd/main.go

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata wget
COPY --from=builder /bin/ingestion /bin/ingestion
COPY --from=builder /app/ingestion/migrations/ /migrations/
EXPOSE 8080
ENTRYPOINT ["/bin/ingestion"]
