# Production images for compose.yaml. Every stage is built from this checkout;
# third-party base images are pinned by digest and can be overridden with the
# documented build arguments (see docs/deploy/COMPOSE.md and deploy/bom.lock.json).
#
# Targets:
#   gateway platform <9 modules> ops-worker build-runner release-runner
#   session-gateway   application images (scratch; unprivileged uid 65532)
#   init              one-shot deploy-init binary for init-secrets / init-db
#   minio-init        deploy-init + mc for bucket/user/policy provisioning
#   minio             MinIO server + health probe, built from the pinned source lock

ARG GO_IMAGE=docker.m.daocloud.io/library/golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e
ARG GO_RUNNER_IMAGE=docker.m.daocloud.io/library/golang:1.26.12-bookworm@sha256:d82c8c8dab5c865232fec0667bc1d1e7796800739ec1cac0c9ba88dd744adeb0
ARG NODE_IMAGE=docker.m.daocloud.io/library/node:24-bookworm-slim@sha256:57701ab7c5e907b8a28c043c4ae5dad66156fc2016bc05602f07d688cf2c0202
ARG PYTHON_IMAGE=docker.m.daocloud.io/library/python:3.12-slim-bookworm@sha256:632b142d1919e68b62ff253ce73cec78dc0ea7ae7809f096f50e36311ac3d0b2
ARG GOPROXY_ARG=https://goproxy.cn,direct
ARG NPM_REGISTRY=https://registry.npmmirror.com
ARG PIP_INDEX_URL=https://pypi.org/simple

# ---------------------------------------------------------------- Go builds --
FROM ${GO_IMAGE} AS go-build
ARG GOPROXY_ARG
ENV CGO_ENABLED=0 GOPROXY=${GOPROXY_ARG} GOTOOLCHAIN=local GOFLAGS=-mod=readonly
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY compose_assets.go ./
COPY deploy/trusted-services.json ./deploy/trusted-services.json
COPY backend ./backend
RUN set -eu; mkdir -p /out; \
    for name in gateway platform asset observability automation delivery alert aiops knowledge itsm bastion ops-worker build-runner release-runner session-gateway deploy-init; do \
      echo "building ${name}"; \
      go build -buildvcs=false -trimpath -ldflags="-s -w" -o /out/${name} ./backend/cmd/${name}; \
    done

# The native build-runner compiles jobs with the toolchain named by the
# delivery protocol (go1.26.12), independently from the application compiler.
FROM ${GO_RUNNER_IMAGE} AS go-runner-toolchain

# ----------------------------------------------------------------- frontend ---
FROM ${NODE_IMAGE} AS web-build
ARG NPM_REGISTRY
WORKDIR /web
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --registry=${NPM_REGISTRY} --replace-registry-host=always --no-audit --no-fund
COPY frontend/ ./
RUN npm run build

# ----------------------------------------------------- MinIO / mc (source) -----
FROM ${GO_IMAGE} AS minio-build
ARG GOPROXY_ARG
ENV CGO_ENABLED=0 GOPROXY=${GOPROXY_ARG} GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
COPY deploy/upstream/minio.mod deploy/upstream/minio.sum deploy/upstream/mc.mod deploy/upstream/mc.sum ./
RUN set -eu; mkdir -p /out; \
    go mod download -json github.com/minio/minio@v0.0.0-20260212201848-7aac2a2c5b7c > /tmp/minio.json; \
    grep -q '"Sum": "h1:/qdoYujxF5MBLDMVLeiYJ/7fBa1HikX39Dvzb9Ji8pA="' /tmp/minio.json; \
    cd "$(go env GOMODCACHE)/github.com/minio/minio@v0.0.0-20260212201848-7aac2a2c5b7c"; \
    go build -mod=readonly -modfile=/src/minio.mod -trimpath -buildvcs=false -ldflags='-s -w' -o /out/minio .; \
    cd /src; \
    go mod download -json github.com/minio/mc@v0.0.0-20250813083541-7394ce0dd2a8 > /tmp/mc.json; \
    grep -q '"Sum": "h1:9tuRE4iEaDkuxatxe7pddYYh1SX5mT0/D0haofZFeTY="' /tmp/mc.json; \
    cd "$(go env GOMODCACHE)/github.com/minio/mc@v0.0.0-20250813083541-7394ce0dd2a8"; \
    go build -mod=readonly -modfile=/src/mc.mod -trimpath -buildvcs=false -ldflags='-s -w' -o /out/mc .

# ------------------------------------------------------------ application ----
FROM scratch AS gateway
COPY --from=go-build /out/gateway /service
COPY --from=web-build /web/dist /www
USER 65532:65532
EXPOSE 80
ENTRYPOINT ["/service"]

FROM scratch AS platform
COPY --from=go-build /out/platform /service
USER 65532:65532
EXPOSE 8443
ENTRYPOINT ["/service"]

FROM scratch AS asset
COPY --from=go-build /out/asset /service
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/service"]

FROM scratch AS observability
COPY --from=go-build /out/observability /service
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/service"]

FROM scratch AS automation
COPY --from=go-build /out/automation /service
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/service"]

FROM scratch AS delivery
COPY --from=go-build /out/delivery /service
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/service"]

FROM scratch AS alert
COPY --from=go-build /out/alert /service
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/service"]

FROM scratch AS aiops
COPY --from=go-build /out/aiops /service
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/service"]

FROM scratch AS knowledge
COPY --from=go-build /out/knowledge /service
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/service"]

FROM scratch AS itsm
COPY --from=go-build /out/itsm /service
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/service"]

FROM scratch AS bastion
COPY --from=go-build /out/bastion /service
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/service"]

FROM scratch AS release-runner
COPY --from=go-build /out/release-runner /service
USER 65532:65532
ENTRYPOINT ["/service"]

FROM scratch AS session-gateway
COPY --from=go-build /out/session-gateway /service
USER 65532:65532
EXPOSE 8081
ENTRYPOINT ["/service"]

# The build runner's native compiler needs /usr/local/go (go1.26.12), as in the
# existing deploy/Build.Dockerfile. It has no shell and no package manager.
FROM scratch AS build-runner
COPY --from=go-runner-toolchain /usr/local/go /usr/local/go
COPY --from=go-build /out/build-runner /service
USER 65532:65532
ENTRYPOINT ["/service"]

# ops-worker keeps the existing Python/Ansible runtime and hash-locked requirements.
FROM ${PYTHON_IMAGE} AS ops-worker
ARG PIP_INDEX_URL
ENV PYTHONDONTWRITEBYTECODE=1
COPY deploy/ops-requirements.txt /requirements.txt
RUN python -m pip install --disable-pip-version-check --only-binary=:all: --no-cache-dir --require-hashes --index-url=${PIP_INDEX_URL} -r /requirements.txt
COPY --from=go-build /out/ops-worker /service
USER 65532:65532
ENTRYPOINT ["/service"]

# ------------------------------------------------------------- one-shot jobs --
FROM scratch AS init
COPY --from=go-build /out/deploy-init /deploy-init
ENTRYPOINT ["/deploy-init"]

FROM scratch AS minio-init
COPY --from=go-build /out/deploy-init /deploy-init
COPY --from=minio-build /out/mc /mc
ENTRYPOINT ["/deploy-init"]

# ------------------------------------------------------------- MinIO server --
FROM scratch AS minio
COPY --from=minio-build /out/minio /minio
COPY --from=go-build /out/deploy-init /deploy-init
COPY --chown=65532:65532 deploy/compose/minio-data/ /data/
USER 65532:65532
EXPOSE 9000
ENTRYPOINT ["/minio"]
CMD ["server", "--certs-dir", "/run/secrets", "--address", ":9000", "/data"]
