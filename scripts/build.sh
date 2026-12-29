#!/bin/sh
set -eu

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
  printf '%s\n' 'Usage: sh scripts/build.sh OUTPUT' >&2
  exit 2
fi

version=${BUILD_VERSION:-}
if [ -z "$version" ]; then
  if version=$(git describe --tags --dirty --match 'v[0-9]*' 2>/dev/null); then
    :
  elif revision=$(git rev-parse --short=12 HEAD 2>/dev/null); then
    version="dev+$revision"
  else
    version=dev
  fi
fi

# Keep the version a single safe Go linker-flag value.
case "$version" in
  ''|*[!a-zA-Z0-9._+-]*)
    printf '%s\n' 'Invalid BUILD_VERSION: use letters, digits, dot, underscore, plus or hyphen.' >&2
    exit 2
    ;;
esac

build_time=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
exec go build -trimpath -ldflags "-s -w -X main.buildVersion=$version -X main.buildTime=$build_time" -o "$1" .
