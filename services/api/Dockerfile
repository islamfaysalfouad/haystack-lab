# ---- build stage ----
FROM golang:1.25-alpine AS build
WORKDIR /src
# go.mod + go.sum first: this layer is cached until dependencies change.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /api .

# ---- runtime stage ----
FROM alpine:3.20
RUN adduser -D -u 10001 app
USER app
COPY --from=build /api /api
ENV LISTEN_ADDR=:8080
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=2s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/api"]
