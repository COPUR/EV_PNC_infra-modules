#!/usr/bin/env bash
# Opens idempotent template-update pull requests on generated Spring Boot service repositories.
#
# Usage:
#   TEMPLATE_VERSION=1.1.0 scripts/sync-spring-template-prs.sh OWNER/REPO [OWNER/REPO ...]
# Environment:
#   TEMPLATE_VERSION  target semver written into .spring-template.json (default: 1.0.0)
#   BASE_BRANCH       base branch for opened pull requests (default: main)
#   DRY_RUN=1         render and verify locally, print planned PR action, make zero remote writes
set -Eeuo pipefail

if [ "$#" -eq 0 ]; then
  echo "usage: scripts/sync-spring-template-prs.sh OWNER/REPO [OWNER/REPO ...]" >&2
  exit 2
fi

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/.." && pwd)"
tpl_dir="$root/templates/spring-service"
version="${TEMPLATE_VERSION:-1.0.0}"
base_branch="${BASE_BRANCH:-main}"

if ! printf '%s' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.]+)?$'; then
  echo "error: invalid TEMPLATE_VERSION '$version' (expected semver X.Y.Z)" >&2
  exit 2
fi

slug_re='^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$'
for repo in "$@"; do
  if ! printf '%s' "$repo" | grep -Eq "$slug_re"; then
    echo "error: invalid repository slug '$repo' (expected OWNER/REPO)" >&2
    exit 2
  fi
done

command -v gh >/dev/null 2>&1 || { echo "error: gh CLI is required" >&2; exit 1; }
command -v go >/dev/null 2>&1 || { echo "error: go toolchain is required" >&2; exit 1; }
gh auth status >/dev/null 2>&1 || { echo "error: gh is not authenticated" >&2; exit 1; }

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

branch="chore/spring-template-sync-v${version}"

idx=0
for repo in "$@"; do
  idx=$((idx + 1))
  clone_dir="$work/repo_${idx}"
  echo "== $repo (target template v${version})"
  gh repo clone "$repo" "$clone_dir"

  if [ ! -f "$clone_dir/.spring-template.json" ]; then
    echo "error: $repo does not contain .spring-template.json" >&2
    exit 1
  fi

  existing_pr="$(gh pr list -R "$repo" --head "$branch" --state open --json url --jq '.[0].url' 2>/dev/null || true)"
  if [ -n "$existing_pr" ] && [ "$existing_pr" != "null" ]; then
    echo "  open template-update PR already exists for $branch: $existing_pr (skipping duplicate)"
    continue
  fi

  git -C "$clone_dir" checkout -B "$branch"
  go -C "$root" run ./cmd/pnc-spring-template sync-dir \
    --template-dir "$tpl_dir" \
    --repo-dir "$clone_dir" \
    --template-version "$version"

  if [ -z "$(git -C "$clone_dir" status --porcelain)" ]; then
    echo "  already up to date at template v${version}; no PR needed"
    continue
  fi

  if [ -n "${DRY_RUN:-}" ]; then
    echo "  [dry-run] would commit, push $branch, and open PR against $base_branch on $repo"
    continue
  fi

  git -C "$clone_dir" config user.name "${GIT_AUTHOR_NAME:-linux-agent-host-pilot[bot]}"
  git -C "$clone_dir" config user.email "${GIT_AUTHOR_EMAIL:-373034877+linux-agent-host-pilot[bot]@users.noreply.github.com}"
  git -C "$clone_dir" add -A
  git -C "$clone_dir" commit -m "chore(template): sync spring-service golden-path template v${version}"
  git -C "$clone_dir" push -u origin "$branch"

  pr_url="$(gh pr create -R "$repo" \
    --base "$base_branch" \
    --head "$branch" \
    --title "chore(template): sync spring-service golden-path template v${version}" \
    --body "Automated sync of Golden-Path Spring Boot service template (\`templates/spring-service\` v${version}) from \`EV_PNC_infra-modules\` (\`PLT-3\` / \`X-05\`).")"
  echo "  opened PR: $pr_url"
done
