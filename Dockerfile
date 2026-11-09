// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

# -- Build textaday (with Go) --
FROM golang:1.26-alpine3.23 AS go-builder
RUN apk add --no-cache git ca-certificates build-base olm-dev zlib-dev

WORKDIR /build
# Copy all files needed for Go build
COPY go.mod go.sum *.yaml *.sh ./
COPY cmd/. cmd/.
COPY internal/. internal/.
COPY fixtures/. fixtures/.

RUN chmod +x ./build-go.sh ./docker-run.sh && ./build-go.sh

# -- Run textaday --
FROM alpine:3.23

ENV UID=1337 \
    GID=1337 \
    TEXTADAY_FIXTURES_DIR=/opt/textaday/fixtures

RUN apk add --no-cache su-exec ca-certificates bash yq-go olm tzdata

COPY --from=go-builder /build/textaday /usr/bin/textaday
COPY --from=go-builder /build/docker-run.sh /docker-run.sh
COPY --from=go-builder /build/fixtures /opt/textaday/fixtures
VOLUME /data

CMD ["/docker-run.sh"]
