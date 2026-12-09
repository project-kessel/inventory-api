# Build stage — the Go toolchain embeds the validated FIPS module
# in all binaries automatically.
FROM registry.access.redhat.com/hi/go:1.27.4-fips@sha256:03882cd10e2f4d6302e3613f60ed4098a42e3ac8ee72f6f49d20d6fd58903a54 AS builder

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
