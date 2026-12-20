# syntax=docker/dockerfile:1

# Build: statisches Binary ohne cgo, für die Zielplattform kreuzkompiliert
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
ARG DATE=unknown
WORKDIR /src
COPY . .
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -buildvcs=false \
      -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
      -o /out/domainhaven ./cmd/domainhaven \
 && mkdir -p /out/data

# Laufzeit: distroless ohne Shell, Benutzer nonroot (65532)
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
LABEL org.opencontainers.image.title="DomainHaven" \
      org.opencontainers.image.description="Self-hosted overview of a domain portfolio across registrars" \
      org.opencontainers.image.source="https://github.com/domainhaven/domainhaven" \
      org.opencontainers.image.licenses="MIT"
COPY --from=build /out/domainhaven /usr/local/bin/domainhaven
# Ein leeres benanntes Volume übernimmt Besitzer und Rechte dieses Verzeichnisses
COPY --from=build --chown=65532:65532 --chmod=0750 /out/data /data
# SBOM, Funde zum Build-Zeitpunkt (SARIF) und VEX als letzte Schicht: die Instanz
# liest sie offline. CI legt SBOM und scan.sarif je Plattform unter
# sbom/<arch>/ ab (check.sh sbom); ohne sie (lokaler Build) enthält das Image
# nur die VEX-Datei. Die signierte SBOM-Attestierung in der Registry ist die
# maßgebliche Kopie (docs/releases.md).
ARG TARGETARCH
COPY vex/domainhaven.openvex.json sbom/${TARGETARCH}* /usr/share/sbom/
USER 65532:65532
ENV DOMAINHAVEN_DATA_DIR=/data
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/usr/local/bin/domainhaven", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/domainhaven"]
CMD ["serve"]
