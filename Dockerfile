# syntax=docker/dockerfile:1

# ---- builder ----
FROM --platform=$BUILDPLATFORM golang:1.26 AS builder
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -ldflags="-s -w" -trimpath -o /dispatch ./cmd/server

# ---- runtime ----
FROM scratch
COPY --from=builder /dispatch /dispatch
COPY config.json /config.json
EXPOSE 54598
ENTRYPOINT ["/dispatch", "-config", "/config.json"]
