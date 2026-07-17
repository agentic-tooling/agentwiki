FROM golang:1.25.12-bookworm AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

ARG VERSION=dev
ARG REVISION=
ARG BUILD_DATE=

RUN CGO_ENABLED=1 go build -trimpath \
	-ldflags "-X github.com/agentic-tooling/agentwiki/internal/buildinfo.Version=${VERSION} -X github.com/agentic-tooling/agentwiki/internal/buildinfo.Commit=${REVISION} -X github.com/agentic-tooling/agentwiki/internal/buildinfo.BuildTime=${BUILD_DATE}" \
	-o /out/agentwiki ./cmd/agentwiki

FROM debian:12.14-slim AS runtime

ARG VERSION=dev
ARG REVISION=
ARG BUILD_DATE=

LABEL org.opencontainers.image.title="AgentWiki" \
	org.opencontainers.image.description="Deterministic AgentWiki CLI runtime" \
	org.opencontainers.image.version="${VERSION}" \
	org.opencontainers.image.revision="${REVISION}" \
	org.opencontainers.image.created="${BUILD_DATE}" \
	org.opencontainers.image.source="https://github.com/agentic-tooling/agentwiki" \
	org.opencontainers.image.licenses="MIT"

RUN apt-get update \
	&& apt-get install -y --no-install-recommends ca-certificates git \
	&& rm -rf /var/lib/apt/lists/* \
	&& mkdir -p /workspace /home/agentwiki \
	&& chown 65532:65532 /workspace /home/agentwiki

COPY --from=builder /out/agentwiki /usr/local/bin/agentwiki

WORKDIR /workspace
ENV HOME=/home/agentwiki
USER 65532:65532
ENTRYPOINT ["agentwiki"]
