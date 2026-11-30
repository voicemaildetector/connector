ARG BASE=debian:bookworm
FROM ${BASE}
ARG BASE
ARG VERSION
ARG SOURCE=https://downloads.asterisk.org/pub/telephony/asterisk
ARG SSL=libssl-dev
RUN set -eux; \
    codename="${BASE#*:}"; \
    case "$codename" in \
      jessie|stretch) security="$codename/updates";; \
      *) security="$codename-security";; \
    esac; \
    case "$codename" in jessie|stretch|buster|bullseye) \
      printf 'deb [trusted=yes] http://archive.debian.org/debian %s main\ndeb [trusted=yes] http://archive.debian.org/debian-security %s main\n' "$codename" "$security" > /etc/apt/sources.list; \
      echo 'Acquire::Check-Valid-Until "false";' > /etc/apt/apt.conf.d/10archive;; \
    esac; \
    ulimit -n 1024; \
    apt-get update; \
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends --allow-unauthenticated \
      build-essential ca-certificates curl wget pkg-config ${SSL} libncurses5-dev libnewt-dev \
      libxml2-dev libsqlite3-dev uuid-dev libjansson-dev libedit-dev \
      perl python3 patch bzip2 xz-utils sox procps; \
    rm -rf /var/lib/apt/lists/*
WORKDIR /usr/src
RUN set -eux; \
    case "$VERSION" in *-vici) url="http://download.vicidial.com/required-apps/asterisk-$VERSION.tar.gz";; \
      *) url="$SOURCE/releases/asterisk-$VERSION.tar.gz"; curl -fsI "$url" >/dev/null || url="$SOURCE/old-releases/asterisk-$VERSION.tar.gz";; esac; \
    for try in 1 2 3 4 5; do curl -fsSL "$url" -o asterisk.tgz && break; sleep 10; done; test -s asterisk.tgz; mkdir /tmp/src; tar xzf asterisk.tgz -C /tmp/src; rm asterisk.tgz; \
    mv "$(dirname "$(find /tmp/src -maxdepth 3 -name configure -printf '%d %p\n' | sort -n | head -1 | cut -d' ' -f2)")" /usr/src/asterisk
WORKDIR /usr/src/asterisk
RUN set -eux; \
    flags=""; \
    if ./configure --help | grep -q -- '--with-pjproject-bundled'; then flags="$flags --without-pjproject-bundled"; fi; \
    if ./configure --help | grep -q -- '--with-jansson-bundled' && ! pkg-config --atleast-version=2.11 jansson; then flags="$flags --with-jansson-bundled"; fi; \
    ./configure $flags --without-pjproject > /tmp/configure.log 2>&1 || (tail -50 /tmp/configure.log; exit 1); \
    make menuselect.makeopts; \
    menuselect/menuselect --disable BUILD_NATIVE menuselect.makeopts || true; \
    make -j"$(nproc)" > /tmp/make.log 2>&1 || (grep -n -B5 -E 'error|Error' /tmp/make.log | tail -60; exit 1); \
    make install > /dev/null; \
    asterisk -V
COPY etc/ /etc/asterisk/
CMD ["asterisk", "-f", "-vvv"]
