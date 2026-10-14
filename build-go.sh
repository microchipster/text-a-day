#!/bin/sh
set -eu

go build -tags matrix -trimpath -ldflags "-s -w" -o textaday ./cmd/textaday
