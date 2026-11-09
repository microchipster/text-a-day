#!/bin/sh
# SPDX-FileCopyrightText: 2026 Slavi Pantaleev
#
# SPDX-License-Identifier: AGPL-3.0-or-later

set -eu

go build -tags matrix -trimpath -ldflags "-s -w" -o textaday ./cmd/textaday
