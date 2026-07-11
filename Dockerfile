# -- Build textaday (with Go) --
FROM golang:1.26-alpine3.23 AS go-builder
RUN apk add --no-cache git ca-certificates build-base olm-dev zlib-dev

WORKDIR /build
# Copy all files needed for Go build
COPY go.mod go.sum *.yaml *.sh ./
COPY cmd/. cmd/.
COPY internal/. internal/.
COPY fixtures/. fixtures/.
COPY data/quote_of_the_day.csv data/quote_of_the_day.csv
COPY data/quote_of_the_day.txt data/quote_of_the_day.txt
COPY data/dictionary.db data/dictionary.db

RUN chmod +x ./build-go.sh ./docker-run.sh && ./build-go.sh

# -- Run textaday --
FROM alpine:3.23

ENV UID=1337 \
    GID=1337 \
    TEXTADAY_FIXTURES_DIR=/opt/textaday/fixtures

RUN apk add --no-cache ffmpeg su-exec ca-certificates bash jq curl yq-go olm tzdata

COPY --from=go-builder /build/textaday /usr/bin/textaday
COPY --from=go-builder /build/docker-run.sh /docker-run.sh
COPY --from=go-builder /build/fixtures /opt/textaday/fixtures
COPY --from=go-builder /build/data/quote_of_the_day.csv /opt/textaday/quote_of_the_day.csv
COPY --from=go-builder /build/data/quote_of_the_day.txt /opt/textaday/quote_of_the_day.txt
COPY --from=go-builder /build/data/dictionary.db /opt/textaday/dictionary.db
VOLUME /data

CMD ["/docker-run.sh"]
