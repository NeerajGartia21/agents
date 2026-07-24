# Multi-stage build: compile static binaries, then run on a tiny base image.
FROM golang:1.24-alpine AS build
WORKDIR /src

# Cache dependencies first.
COPY go.mod go.sum ./
RUN go mod download

# Build both binaries. Web assets are embedded via //go:embed.
COPY . .
RUN CGO_ENABLED=0 go build -o /out/chatbot ./cmd/chatbot
RUN CGO_ENABLED=0 go build -o /out/ingestion ./cmd/ingestion

FROM alpine:3.20
WORKDIR /app
COPY --from=build /out/chatbot /app/chatbot
COPY --from=build /out/ingestion /app/ingestion
EXPOSE 8000 8001
CMD ["/app/chatbot"]