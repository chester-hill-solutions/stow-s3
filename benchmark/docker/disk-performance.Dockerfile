FROM node:25.9.0-bookworm-slim@sha256:81db02c4b671288a03915da9534dbd54f96d0e7c24d80ccc54f5b36b2e684370 AS node
FROM golang:1.25.6-bookworm@sha256:f4490d7b261d73af4543c46ac6597d7d101b6e1755bcdd8c5159fda7046b6b3e AS go
FROM ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09 AS check
COPY --from=go /usr/local/go /usr/local/go
COPY --from=node /usr/local /usr/local
ENV GOTOOLCHAIN=local CGO_ENABLED=1 GOPATH=/go BENCH_CLOUD_VERIFY=1 BLOOD_CC=/usr/bin/clang-20 PATH=/usr/local/go/bin:/root/.blood/bin:$PATH
RUN ln -s /usr/local/go/bin/go /usr/local/bin/go && ln -s /usr/local/go/bin/gofmt /usr/local/bin/gofmt
WORKDIR /src
RUN echo 'APT::Sandbox::User "root";' > /etc/apt/apt.conf.d/99docker-sandbox-user && apt-get update && apt-get install -y --no-install-recommends build-essential ca-certificates curl git clang-20 lld-20 && rm -rf /var/lib/apt/lists/*
RUN curl -fsSL --retry 5 --retry-delay 2 --retry-all-errors "https://github.com/anomalyco/blood/raw/2d107f137191b2c89b36998034017627a48fbf34/tools/install/install.sh" -o /tmp/blood-install.sh \
    && sh /tmp/blood-install.sh --version 0.0.19
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN cd blood && blood pkg fetch && mkdir -p target && blood build stow_cabi --emit staticlib --emit-header target/stow_blood.h -o target/libstow_blood.a
RUN mkdir -p /out/verification /tmp/go-cache && chown -R nobody:nogroup /src /out /tmp/go-cache /go/pkg/mod
ENV GOCACHE=/tmp/go-cache
RUN bash -o pipefail -c "su nobody -s /bin/sh -c 'node benchmark/disk-performance.mjs' 2>&1 | tee /out/verification/disk.log"
FROM node:25.9.0-bookworm-slim@sha256:81db02c4b671288a03915da9534dbd54f96d0e7c24d80ccc54f5b36b2e684370
WORKDIR /app
COPY --from=check /out/verification ./verification
COPY benchmark ./benchmark
CMD ["node","benchmark/runner.mjs"]
