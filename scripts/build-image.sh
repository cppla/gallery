#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
version=$(cat internal/gallery/version.txt)
revision=$(git rev-parse HEAD 2>/dev/null || printf unknown)
if [ "$revision" != unknown ] && [ -n "$(git status --porcelain)" ]; then revision="$revision-dirty"; fi
built=$(date -u +%Y-%m-%dT%H:%M:%SZ)
exec docker buildx build --build-arg "VERSION=$version" --build-arg "VCS_REF=$revision" \
  --build-arg "BUILD_DATE=$built" "$@" .
