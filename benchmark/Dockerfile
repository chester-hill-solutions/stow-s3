FROM ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09 AS native
ENV BLOOD_VERSION=0.0.26 BLOOD_CC=/usr/bin/clang-20 PATH=/root/.blood/bin:$PATH
WORKDIR /src
RUN echo 'APT::Sandbox::User "root";' > /etc/apt/apt.conf.d/99docker-sandbox-user && apt-get update && apt-get install -y --no-install-recommends build-essential ca-certificates curl git patch clang-20 lld-20 && rm -rf /var/lib/apt/lists/*
RUN curl -fsSL --retry 5 --retry-delay 2 --retry-all-errors "https://github.com/anomalyco/blood/raw/5e39bf1df33b6f948a10ad29dc8060682bf0233d/tools/install/install.sh" -o /tmp/blood-install.sh \
    && sh /tmp/blood-install.sh --version "${BLOOD_VERSION}"
COPY blood ./blood
RUN cd blood && blood pkg fetch && mkdir -p target && blood build stow_cabi --emit staticlib --emit-header target/stow_blood.h -o target/libstow_blood.a
COPY internal ./internal
COPY --chmod=0755 scripts/check-native-abi.sh ./scripts/
RUN mkdir -p /out && find blood -type f ! -path 'blood/target/*' ! -path 'blood/.blood/*' -print0 > .native-blood-files \
    && BLOOD=/root/.blood/bin/blood scripts/check-native-abi.sh --built && cd blood && blood test
RUN cd blood && blood build stow_blood.main --release --opt z --lto full -o /out/stow-s3

FROM native AS candidate
CMD ["/out/stow-s3", "--help"]
