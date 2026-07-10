#!/bin/bash

if [[ -z "$GID" ]]; then
	GID="$UID"
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BINARY_NAME=/usr/bin/textaday
DATA_DIR="${TEXTADAY_DATA_DIR:-/data}"

if [[ ! -x "$BINARY_NAME" ]]; then
	if [[ -x "$SCRIPT_DIR/textaday" ]]; then
		BINARY_NAME="$SCRIPT_DIR/textaday"
	elif [[ -x "$PWD/textaday" ]]; then
		BINARY_NAME="$PWD/textaday"
	fi
fi

if [[ ! -x "$BINARY_NAME" ]]; then
	echo "textaday binary not found; build it with ./build-go.sh or use the container image"
	exit 1
fi

if [[ "$DATA_DIR" == "/data" && ! -w "$DATA_DIR" ]]; then
	DATA_DIR="$SCRIPT_DIR/data"
fi

mkdir -p "$DATA_DIR"

seed_quote_corpus() {
	if [[ -f "$DATA_DIR/quote_of_the_day.csv" ]]; then
		return
	fi
	for candidate in \
		"$SCRIPT_DIR/data/quote_of_the_day.csv" \
		"$SCRIPT_DIR/data/quote_of_the_day.txt" \
		"$SCRIPT_DIR/quote_of_the_day.csv" \
		"$SCRIPT_DIR/quote_of_the_day.txt" \
		"/opt/textaday/quote_of_the_day.csv" \
		"/opt/textaday/quote_of_the_day.txt"; do
		if [[ -f "$candidate" ]]; then
			cp "$candidate" "$DATA_DIR/quote_of_the_day.csv"
			return
		fi
	done
}
export TEXTADAY_DATA_DIR="$DATA_DIR"

# Define functions.
function fixperms {
	if [[ "$(id -u)" == 0 ]]; then
		chown -R $UID:$GID "$DATA_DIR"
	fi

	# /opt/textaday/fixtures is read-only, so disable file logging if it's pointing there.
	if [[ -f "$DATA_DIR/config.yaml" && "$(yq e '.logging.writers[1].filename' "$DATA_DIR/config.yaml")" == "./logs/textaday.log" ]]; then
		yq -I4 e -i 'del(.logging.writers[1])' "$DATA_DIR/config.yaml"
	fi
}

if [[ ! -f "$DATA_DIR/config.yaml" ]]; then
	$BINARY_NAME -c "$DATA_DIR/config.yaml" -e
	seed_quote_corpus
	echo "Didn't find a config file."
	echo "Copied default config file to $DATA_DIR/config.yaml"
	echo "Modify that config file to your liking."
	echo "Start the container again after that to generate the registration file."
	exit
fi

if [[ "$DATA_DIR" == "/data" ]]; then
	yq -I4 e -i '.data_dir = "/data"' "$DATA_DIR/config.yaml"
fi

seed_quote_corpus

if [[ ! -f "$DATA_DIR/registration.yaml" ]]; then
	$BINARY_NAME -g -c "$DATA_DIR/config.yaml" -r "$DATA_DIR/registration.yaml" || exit $?
	seed_quote_corpus
	echo "Didn't find a registration file."
	echo "Generated one for you."
	echo "See https://docs.mau.fi/bridges/general/registering-appservices.html on how to use it."
	exit
fi

cd "$DATA_DIR"
fixperms

DLV=/usr/bin/dlv
if [ -x "$DLV" ]; then
    if [ "$DBGWAIT" != 1 ]; then
        NOWAIT=1
    fi
    BINARY_NAME="${DLV} exec ${BINARY_NAME} ${NOWAIT:+--continue --accept-multiclient} --api-version 2 --headless -l :4040"
fi

exec su-exec $UID:$GID $BINARY_NAME
