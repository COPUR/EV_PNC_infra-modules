#!/usr/bin/env bash
# Renders a new or existing Golden-Path Spring Boot service from templates/spring-service.
set -Eeuo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/../.." && pwd)"

exec go -C "$root" run ./cmd/pnc-spring-template generate --template-dir "$here" "$@"
