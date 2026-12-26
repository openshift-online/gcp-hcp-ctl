FROM registry.access.redhat.com/hi/go:1.27-fips-builder AS builder

ARG APP_VERSION=dev
ARG APP_COMMIT=unknown
ARG APP_DATE=

WORKDIR /opt/app-root/src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ cmd/
COPY internal/ internal/
COPY pkg/ pkg/

RUN set -eux; \
    case "$APP_VERSION" in refs/tags/*) APP_VERSION="${APP_VERSION#refs/tags/}";; esac; \
    [ -n "$APP_DATE" ] || APP_DATE="$(date -u '+%Y-%m-%dT%H:%M:%SZ')"; \
    MODULE=github.com/openshift-online/gcp-hcp-ctl; \
    CGO_ENABLED=0 go build -trimpath -buildvcs=false \
      -ldflags "-X ${MODULE}/pkg/cli.version=${APP_VERSION} -X ${MODULE}/pkg/cli.commit=${APP_COMMIT} -X ${MODULE}/pkg/cli.date=${APP_DATE} -X ${MODULE}/pkg/update.ReleaseBuild=true" \
      -o bin/osd ./cmd/osd

# The container image ships only the Linux binary. The multi-platform release
# archives are built and published from a release manager's machine by
# hack/release-build.sh; nothing consumes /releases from this image.
FROM registry.access.redhat.com/hi/static:latest

ARG APP_COMMIT=unknown

LABEL org.opencontainers.image.title="gcp-hcp-ctl" \
      org.opencontainers.image.description="CLI for managing GCP Hosted Control Plane (HCP) clusters" \
      org.opencontainers.image.source="https://github.com/openshift-online/gcp-hcp-ctl" \
      org.opencontainers.image.vendor="Red Hat" \
      org.opencontainers.image.revision="${APP_COMMIT}" \
      com.redhat.component="gcp-hcp-ctl" \
      name="gcp-hcp-ctl" \
      version="0.1" \
      release="1" \
      vcs-type="git" \
      vcs-ref="${APP_COMMIT}" \
      url="https://github.com/openshift-online/gcp-hcp-ctl" \
      vendor="Red Hat, Inc." \
      distribution-scope="release" \
      summary="CLI for managing GCP Hosted Control Plane (HCP) clusters" \
      description="CLI for managing GCP Hosted Control Plane (HCP) clusters" \
      io.k8s.description="CLI for managing GCP Hosted Control Plane (HCP) clusters" \
      io.k8s.display-name="gcp-hcp-ctl" \
      cpe="cpe:/a:redhat:gcp_hcp_ctl:1.0::el9"

WORKDIR /app
COPY --from=builder /opt/app-root/src/bin/osd /app/osd
USER 1001
ENTRYPOINT ["/app/osd"]
