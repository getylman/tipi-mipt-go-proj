FROM golang:1.25.3-alpine AS builder
WORKDIR /app
ENV GOWORK=off
COPY shared/ ./shared/
COPY pricing/ ./pricing/
WORKDIR /app/pricing
RUN go mod download
RUN CGO_ENABLED=0 go build -o /bin/pricing ./cmd/main.go

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata wget
COPY --from=builder /bin/pricing /bin/pricing
COPY --from=builder /app/pricing/migrations/ /migrations/
EXPOSE 8081
ENTRYPOINT ["/bin/pricing"]
