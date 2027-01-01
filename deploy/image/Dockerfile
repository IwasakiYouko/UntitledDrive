# SPDX-License-Identifier: AGPL-3.0-only
# The release job supplies a clean export of the tagged sources and the same SHA's web artifact.
FROM golang:1.27.5-alpine3.25 AS go
FROM alpine:3.25 AS build
COPY --from=go /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:$PATH CGO_ENABLED=1 GOTOOLCHAIN=local
RUN apk add --no-cache --upgrade build-base coreutils linux-headers pkgconf nasm bash python3 tar xz bzip2 \
    libpq-dev libsodium-dev openssl-dev libssh2-dev zlib-dev nginx ca-certificates-bundle curl ffmpeg x264
COPY deploy/image/sources.py /build/sources.py
RUN python3 /build/sources.py

# The Alpine curl package may omit SFTP. Keep HTTPS, AWS SigV4 and libssh2.
WORKDIR /build/curl
RUN ./configure --disable-shared --enable-static --with-openssl --with-libssh2 \
      --with-ca-bundle=/etc/ssl/certs/ca-certificates.crt --without-ca-path \
      --disable-ldap --disable-ldaps --without-libpsl --without-libidn2 \
      --without-brotli --without-zstd --without-nghttp2 --without-nghttp3 \
    && make -j4 && install -Dm755 src/curl /out/usr/bin/curl

# FFmpeg and ffprobe run as separate GPL programs. No implicit codec dependencies.
WORKDIR /build/x264
RUN ./configure --prefix=/codec --enable-static --enable-pic --disable-cli --disable-opencl \
    && make -j4 && make install && cp config.mak /notices/x264/
WORKDIR /build/ffmpeg
RUN PKG_CONFIG_PATH=/codec/lib/pkgconfig ./configure --disable-autodetect \
      --disable-doc --disable-debug --disable-network --disable-devices --disable-ffplay \
      --enable-gpl --enable-version3 --enable-libx264 --enable-zlib \
    && make -j4 ffmpeg ffprobe && install -m755 ffmpeg ffprobe /out/usr/bin/ \
    && /out/usr/bin/ffmpeg -buildconf > /notices/ffmpeg/buildconf.txt 2>&1

WORKDIR /src
COPY go.mod ./
COPY cmd/drive/ cmd/drive/
COPY cmd/drive-node/ cmd/drive-node/
RUN --network=none go build -trimpath -tags timetzdata -buildvcs=false -o /out/opt/drive/drive ./cmd/drive \
    && go build -trimpath -tags timetzdata -buildvcs=false -o /out/opt/drive/drive-node ./cmd/drive-node

# Copy only the reviewed Alpine runtime files. No package manager, shell or BusyBox layer.
COPY deploy/image/nice.c /build/nice.c
RUN set -eu; \
    cc -Os -o /out/usr/bin/nice /build/nice.c; \
    install -Dm755 /usr/sbin/nginx /out/usr/sbin/nginx; \
    install -Dm644 /etc/nginx/mime.types /out/etc/nginx/mime.types; \
    install -Dm644 /etc/ssl/certs/ca-certificates.crt /out/etc/ssl/certs/ca-certificates.crt; \
    install -Dm755 /lib/ld-musl-x86_64.so.1 /out/lib/ld-musl-x86_64.so.1; \
    ln -s ld-musl-x86_64.so.1 /out/lib/libc.musl-x86_64.so.1; \
    mkdir -p /out/usr/lib /out/tmp /out/var/cache/nginx /out/var/run/postgresql; \
    for soname in libcrypto.so.3 libssl.so.3 libpq.so.5 libssh2.so.1 libz.so.1 libpcre2-8.so.0; do \
      file=/usr/lib/$soname; if [ ! -f "$file" ]; then file=/lib/$soname; fi; \
      install -m755 "$file" /out/usr/lib/; \
    done; \
    install -m755 /usr/lib/libsodium.so.[0-9][0-9] /out/usr/lib/; \
    printf 'NAME="Alpine Linux"\nID=alpine\nVERSION_ID=3.25\n' > /out/etc/os-release; \
    printf 'postgres:x:999:999:drive:/nonexistent:/sbin/nologin\n' > /out/etc/passwd; \
    printf 'postgres:x:999:\n' > /out/etc/group; \
    cp /usr/local/go/LICENSE /notices/Go-LICENSE; \
    go version > /notices/Go-version; \
    cp /build/nice.c /notices/
COPY LICENSE web/src/notices.ts deploy/image/Dockerfile deploy/image/sources.py /notices/
COPY deploy/image/nginx.conf /out/etc/nginx/nginx.conf
COPY deploy/nginx.conf /out/etc/nginx/drive.conf
COPY dist/ /out/usr/share/nginx/html/
RUN set -eu; \
    cp /out/usr/share/nginx/html/fonts/NOTICE.txt /out/usr/share/nginx/html/fonts/OFL.txt /notices/; \
    cp -R /notices /out/usr/share/untitleddrive; \
    chmod -R a+rX /out/usr/share; \
    chroot /out /usr/bin/curl -V | grep -w https | grep -w sftp; \
    chroot /out /usr/bin/nice -n 19 ffmpeg -hide_banner -encoders | grep -w libx264; \
    chroot /out /usr/bin/ffprobe -version

FROM scratch
ARG VERSION
ARG REVISION
LABEL org.opencontainers.image.title="UntitledDrive" \
      org.opencontainers.image.source="https://github.com/IwasakiYouko/UntitledDrive" \
      org.opencontainers.image.version=$VERSION \
      org.opencontainers.image.revision=$REVISION \
      org.opencontainers.image.licenses="AGPL-3.0-only"
COPY --from=build /out/ /
ENV PATH=/opt/drive:/usr/sbin:/usr/bin HOME=/nonexistent
USER 999:999
ENTRYPOINT ["/opt/drive/drive"]
