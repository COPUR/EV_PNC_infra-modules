#!/usr/bin/env bash
# End-to-end walking skeleton smoke test for EV_PNC_infra-modules (PLT-9 / UC-PLT-17).
set -euo pipefail

echo "[smoke] Running Go walking skeleton & DORA verification"
go test -race -run TestWalkingSkeleton ./internal/walkingskeleton/...
echo "[smoke] PASS"
