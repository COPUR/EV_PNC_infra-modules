#!/usr/bin/env bash
# Idempotently syncs .github/workflows/ci.yml calling reusable-service-ci.yml across
# EV_PnC_Consent_infra and EV PnC service repositories (PLT-32 / P1-01 / UC-PLT-33).
#
# Usage:
#   INFRA_REF=<40-char-sha> scripts/sync-reusable-ci-prs.sh COPUR/EV_PnC_Consent_infra [OWNER/REPO ...]
#   INFRA_REF=<40-char-sha> scripts/sync-reusable-ci-prs.sh --all-services
# Environment:
#   INFRA_REF         full 40-char commit SHA of COPUR/EV_PNC_infra-modules (defaults to HEAD)
#   OWNER             GitHub org/owner prefix for --all-services (default: COPUR)
#   BASE_BRANCH       base branch for opened pull requests (default: main)
#   DRY_RUN=1         render and verify locally, make zero remote writes
set -Eeuo pipefail

if [ "$#" -eq 0 ]; then
  echo "usage: scripts/sync-reusable-ci-prs.sh [--all-services | OWNER/REPO ...]" >&2
  exit 2
fi

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/.." && pwd)"
infra_ref="${INFRA_REF:-$(git -C "$root" rev-parse HEAD)}"
owner_prefix="${OWNER:-COPUR}"
base_branch="${BASE_BRANCH:-main}"

if ! printf '%s' "$infra_ref" | grep -Eq '^[0-9a-f]{40}$'; then
  echo "error: invalid INFRA_REF '$infra_ref' (expected 40-character lowercase hex SHA)" >&2
  exit 2
fi

targets=()
if [ "$1" = "--all-services" ]; then
  while IFS= read -r repo_name; do
    [ -n "$repo_name" ] && targets+=("${owner_prefix}/${repo_name}")
  done < <(go -C "$root" run ./cmd/pnc-reusable-ci list-repos --components "$root/packaging/components.csv")
else
  targets=("$@")
fi

slug_re='^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$'
for repo in "${targets[@]}"; do
  if ! printf '%s' "$repo" | grep -Eq "$slug_re"; then
    echo "error: invalid repository slug '$repo' (expected OWNER/REPO)" >&2
    exit 2
  fi
done

command -v gh >/dev/null 2>&1 || { echo "error: gh CLI is required" >&2; exit 1; }
command -v go >/dev/null 2>&1 || { echo "error: go toolchain is required" >&2; exit 1; }

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

short_sha="${infra_ref:0:12}"
branch="ci/reusable-service-ci-${short_sha}"

idx=0
for repo in "${targets[@]}"; do
  idx=$((idx + 1))
  clone_dir="$work/repo_${idx}"
  repo_name="${repo#*/}"
  echo "== $repo (pinning reusable-service-ci.yml@$short_sha)"
  gh repo clone "$repo" "$clone_dir"

  existing_pr="$(gh pr list -R "$repo" --head "$branch" --state open --json url --jq '.[0].url' 2>/dev/null || true)"
  if [ -n "$existing_pr" ] && [ "$existing_pr" != "null" ]; then
    echo "  open PR already exists for $branch: $existing_pr (skipping duplicate)"
    continue
  fi

  post_cmd=""
  build_container="true"
  lang="auto"
  if [ "$repo_name" = "EV_PnC_Consent_infra" ]; then
    lang="go"
    build_container="false"
    post_cmd="go run ./cmd/consent-infra-check"
  fi

  git -C "$clone_dir" checkout -B "$branch"
  go -C "$root" run ./cmd/pnc-reusable-ci sync-dir \
    --repo-dir "$clone_dir" \
    --repo-name "$repo_name" \
    --infra-ref "$infra_ref" \
    --language "$lang" \
    --build-container="$build_container" \
    --post-test-command "$post_cmd" >/dev/null

  go -C "$root" run ./cmd/pnc-reusable-ci verify-caller --root "$clone_dir" >/dev/null

  if [ -z "$(git -C "$clone_dir" status --porcelain)" ]; then
    echo "  already up to date at $short_sha; no PR needed"
    continue
  fi

  if [ -n "${DRY_RUN:-}" ]; then
    echo "  [dry-run] would commit, push $branch, and open PR against $base_branch on $repo"
    continue
  fi

  git -C "$clone_dir" config user.name "${GIT_AUTHOR_NAME:-linux-agent-host-pilot[bot]}"
  git -C "$clone_dir" config user.email "${GIT_AUTHOR_EMAIL:-373034877+linux-agent-host-pilot[bot]@users.noreply.github.com}"
  git -C "$clone_dir" add .github/workflows/ci.yml
  git -C "$clone_dir" commit -m "ci(plt-32): adopt reusable-service-ci workflow at ${short_sha}"
  git -C "$clone_dir" push -u origin "$branch"

  pr_url="$(gh pr create -R "$repo" \
    --base "$base_branch" \
    --head "$branch" \
    --title "ci(plt-32): adopt OIDC reusable-service-ci workflow (${short_sha})" \
    --body "Adopts shared multi-language OIDC CI workflow (\`reusable-service-ci.yml@${infra_ref}\`) with CycloneDX SBOM and strict M-02 packaging gate (\`PLT-32\` / \`UC-PLT-33\`).")"
  echo "  opened PR: $pr_url"
done
