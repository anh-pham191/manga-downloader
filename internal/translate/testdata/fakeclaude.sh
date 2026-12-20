#!/bin/sh
# Stands in for the claude CLI in tests: records argv (one per line) and
# stdin to $FAKE_LOG, prints $FAKE_OUT, writes $FAKE_ERR to stderr when
# set, records its working folder to $FAKE_PWD when set, and exits with
# $FAKE_CODE.
{
	for a in "$@"; do printf '%s\n' "$a"; done
	printf -- '--- stdin ---\n'
	cat
} >"$FAKE_LOG"
if [ -n "$FAKE_PWD" ]; then pwd -P >"$FAKE_PWD"; fi
printf '%s' "$FAKE_OUT"
if [ -n "$FAKE_ERR" ]; then printf '%s' "$FAKE_ERR" >&2; fi
exit "${FAKE_CODE:-0}"
