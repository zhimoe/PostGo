#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
host="$(go env GOOS)/$(go env GOARCH)"
platforms="${1:-$host}"
echo "Building PostGo for $platforms"
exec go tool mygo build -platform "$platforms"
