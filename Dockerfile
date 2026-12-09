# Build stage — the Go toolchain embeds the validated FIPS module
# in all binaries automatically.
FROM registry.access.redhat.com/hi/go:1.26.10-fips@sha256:c45403cfaf9d5bd1f7e669e47ca1889842e0e11c18b731dc357aa09f63cbe920 AS builder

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
FROM registry.access.redhat.com/hi/core-runtime:2.43-openssl-fips@sha256:727edca2d13cec285f3556a3aa6be36c2fc0ca7825cc2aa0ced3c6fc16fa027a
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
