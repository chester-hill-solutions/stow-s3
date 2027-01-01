FROM node:25.9.0-bookworm-slim@sha256:81db02c4b671288a03915da9534dbd54f96d0e7c24d80ccc54f5b36b2e684370 AS node
FROM ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09 AS verify
ENV BENCH_CLOUD_VERIFY=1 BLOOD_CC=/usr/bin/clang-20 PATH=/opt/benchmark/.blood/bin:$PATH BLOOD=/opt/benchmark/.blood/bin/blood
COPY --from=ghcr.io/astral-sh/uv:0.13.4@sha256:9f130421e930bfbdc563c00740466603f8723158e90297d07957c2294640262b /uv /usr/local/bin/uv
COPY --from=node /usr/local /usr/local
RUN echo 'APT::Sandbox::User "root";' > /etc/apt/apt.conf.d/99docker-sandbox-user && apt-get update && apt-get install -y --no-install-recommends build-essential python3 make git libnss-myhostname ca-certificates curl openssl clang-20 lld-20 && rm -rf /var/lib/apt/lists/*
RUN sed -i 's/^hosts:.*/hosts: files myhostname dns/' /etc/nsswitch.conf && getent ahostsv4 endpoint.localhost && getent ahostsv4 photos.endpoint.localhost
WORKDIR /src
ADD https://github.com/anomalyco/blood/raw/5e39bf1df33b6f948a10ad29dc8060682bf0233d/tools/install/install.sh /tmp/blood-install.sh
RUN mkdir -p /opt/benchmark && HOME=/opt/benchmark sh /tmp/blood-install.sh --version 0.0.26
COPY . .
RUN mkdir -p /tmp/benchmark-home && cd blood && HOME=/tmp/benchmark-home blood pkg fetch && mkdir -p target && HOME=/tmp/benchmark-home blood build stow_cabi --emit staticlib --emit-header target/stow_blood.h -o target/libstow_blood.a
ENV PLAYWRIGHT_BROWSERS_PATH=/tmp/benchmark-playwright
RUN npm ci --ignore-scripts --prefix packages/stow-s3 && node packages/stow-s3/node_modules/playwright/cli.js install --with-deps chromium
RUN mkdir -p /out/verification /tmp/benchmark-npm /tmp/benchmark-home && chown -R nobody:nogroup /src /out /tmp/benchmark-npm /tmp/benchmark-home /tmp/benchmark-playwright /opt/benchmark
ENV NPM_CONFIG_CACHE=/tmp/benchmark-npm HOME=/tmp/benchmark-home
RUN bash -o pipefail -c "su nobody -s /bin/sh -c 'HOME=/tmp/benchmark-home NPM_CONFIG_CACHE=/tmp/benchmark-npm PLAYWRIGHT_BROWSERS_PATH=/tmp/benchmark-playwright BLOOD=/opt/benchmark/.blood/bin/blood node benchmark/verify.mjs' 2>&1 | tee /out/verification/standards.log"
FROM node:25.9.0-bookworm-slim@sha256:81db02c4b671288a03915da9534dbd54f96d0e7c24d80ccc54f5b36b2e684370
WORKDIR /app
COPY --from=verify /out/verification /app/verification
COPY benchmark ./benchmark
CMD ["node","benchmark/runner.mjs"]
