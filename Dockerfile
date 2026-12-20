# Build stage — the Go toolchain embeds the validated FIPS module
# in all binaries automatically.
FROM registry.access.redhat.com/hi/go:1.27.5-fips@sha256:b5cc2371d9f53ed8b91f7c7de949a1a8bb6008a296056327593c570a374d9b74 AS builder

ARG TARGETARCH

WORKDIR /workspace

COPY go.mod go.sum ./

RUN go mod download

COPY api ./api
COPY cmd ./cmd
COPY internal ./internal
COPY main.go Makefile ./

ARG VERSION
RUN VERSION=${VERSION} make build

# Runtime stage — set GODEBUG so the binary runs in FIPS mode.
FROM registry.access.redhat.com/hi/core-runtime:2.43-openssl-fips@sha256:2f40d8046774ce75fb7d9bdba481424edc9962bb2e894509169b6fdc5724e44f
WORKDIR /
COPY --from=builder /workspace/bin/inventory-api /usr/local/bin/

EXPOSE 8081
EXPOSE 9081
ENV GODEBUG=fips140=on

USER 1001
ENV PATH="$PATH:/usr/local/bin"
ENTRYPOINT ["inventory-api"]

LABEL name="kessel-inventory-api" \
      version="0.0.1" \
      summary="Kessel inventory-api service" \
      description="The Kessel inventory-api service"
