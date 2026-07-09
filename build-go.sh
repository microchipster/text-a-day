#!/bin/sh
set -eu

go build -tags matrix -o textaday ./cmd/textaday
