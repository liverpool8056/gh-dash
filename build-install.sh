#!/usr/bin/env bash
set -euo pipefail

TAG_BUILD=true
TEST_BUILD=false
for arg in "$@"; do
  case "$arg" in
    --no-tag)
      TAG_BUILD=false
      ;;
    --test)
      TEST_BUILD=true
      TAG_BUILD=false
      ;;
    -h|--help)
      echo "Usage: $(basename "$0") [--test] [--no-tag]"
      exit 0
      ;;
    *)
      echo "Error: unknown argument: $arg" >&2
      echo "Usage: $(basename "$0") [--test] [--no-tag]" >&2
      exit 1
      ;;
  esac
done

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

if [[ "$TEST_BUILD" == true ]]; then
  EXT_BIN="${GH_DASH_TEST_BIN:-$HOME/.local/bin/gh-dash-test}"
  EXT_DIR="$(dirname "$EXT_BIN")"
  mkdir -p "$EXT_DIR"
else
  EXT_BIN="${GH_DASH_EXT_BIN:-$HOME/.local/share/gh/extensions/gh-dash/gh-dash}"
  EXT_DIR="$(dirname "$EXT_BIN")"
  if [[ ! -d "$EXT_DIR" ]]; then
    echo "Error: gh-dash extension directory does not exist: $EXT_DIR" >&2
    echo "Install the upstream extension first (gh extension install dlvhdr/gh-dash)." >&2
    exit 1
  fi
fi

UPSTREAM_TAG="$(git describe --tags --abbrev=0 --exclude '*-local.*' 2>/dev/null || echo 'unknown')"

# --- Verify production builds are run from robin-custom -----------------------
verify_branch() {
  local branch
  branch="$(git rev-parse --abbrev-ref HEAD)"
  if [[ "$TEST_BUILD" == true ]]; then
    echo "Test build from branch: $branch"
    return 0
  fi
  if [[ "$branch" != "robin-custom" ]]; then
    echo "Error: HEAD is '$branch', not 'robin-custom'." >&2
    return 1
  fi
  if [[ "$UPSTREAM_TAG" != "unknown" ]]; then
    local ahead
    ahead="$(git rev-list --count "${UPSTREAM_TAG}..HEAD")"
    echo "Branch verified: robin-custom (${ahead} commits ahead of ${UPSTREAM_TAG})."
  fi
}

if ! verify_branch; then
  echo "Aborting: switch to robin-custom (or pass --test to build ghd-test from a branch)." >&2
  exit 1
fi

max_n=0
while IFS= read -r existing_tag; do
  [[ -z "$existing_tag" ]] && continue
  suffix="${existing_tag#"${UPSTREAM_TAG}-local."}"
  if [[ "$suffix" =~ ^[0-9]+$ ]] && (( suffix > max_n )); then
    max_n="$suffix"
  fi
done < <(git tag -l "${UPSTREAM_TAG}-local.*")
LOCAL_TAG="${UPSTREAM_TAG}-local.$((max_n + 1))"

COMMIT_SHA="$(git rev-parse --short HEAD)"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
VERSION_STR="$LOCAL_TAG"
if [[ "$TEST_BUILD" == true ]]; then
  VERSION_STR="${UPSTREAM_TAG}-test"
elif [[ "$TAG_BUILD" == false ]]; then
  VERSION_STR="${UPSTREAM_TAG}-local"
fi

TMP_BIN="$(mktemp -t gh-dash-build.XXXXXX)"
cleanup() {
  rm -f "$TMP_BIN" "${EXT_BIN}.new"
}
trap cleanup EXIT

echo "Building gh-dash ($VERSION_STR, commit $COMMIT_SHA)..."
LDFLAGS="-s -w"
LDFLAGS="$LDFLAGS -X github.com/dlvhdr/gh-dash/v4/cmd.Version=$VERSION_STR"
LDFLAGS="$LDFLAGS -X github.com/dlvhdr/gh-dash/v4/cmd.Commit=$COMMIT_SHA"
LDFLAGS="$LDFLAGS -X github.com/dlvhdr/gh-dash/v4/cmd.Date=$BUILD_DATE"
LDFLAGS="$LDFLAGS -X github.com/dlvhdr/gh-dash/v4/cmd.BuiltBy=build-install.sh"

go build -ldflags "$LDFLAGS" -o "$TMP_BIN" .

echo "Verifying ISSUE_ADVANCED search query in built binary..."
if ! strings "$TMP_BIN" | grep -F "search(type: ISSUE_ADVANCED" >/dev/null; then
  echo "Error: built binary does not contain 'search(type: ISSUE_ADVANCED' — aborting install." >&2
  exit 1
fi

BACKUP_BIN=""
if [[ "$TEST_BUILD" == false && -e "$EXT_BIN" ]]; then
  BACKUP_BIN="${EXT_BIN}.bak-$(date +%Y%m%d-%H%M%S)"
  cp -p "$EXT_BIN" "$BACKUP_BIN"
  echo "Backed up existing binary to: $BACKUP_BIN"
fi

cp "$TMP_BIN" "${EXT_BIN}.new"
chmod +x "${EXT_BIN}.new"
codesign --sign - --force "${EXT_BIN}.new"
mv -f "${EXT_BIN}.new" "$EXT_BIN"

echo "Verifying installed binary..."
codesign --verify --verbose "$EXT_BIN"
strings "$EXT_BIN" | grep "search(type: ISSUE_ADVANCED"
"$EXT_BIN" --version

MANIFEST_FILE="${EXT_DIR}/manifest.yml"
if [[ "$TEST_BUILD" == false && -f "$MANIFEST_FILE" && "$UPSTREAM_TAG" != "unknown" ]] && grep -q '^tag:' "$MANIFEST_FILE"; then
  sed -i '' "s/^tag:.*/tag: ${UPSTREAM_TAG}/" "$MANIFEST_FILE"
  echo "Updated ${MANIFEST_FILE} tag to: ${UPSTREAM_TAG}"
fi

CREATED_TAG=""
if [[ "$TAG_BUILD" == true ]]; then
  if git diff --quiet && git diff --cached --quiet; then
    git tag -a "$LOCAL_TAG" -m "Local build installed from ${UPSTREAM_TAG} (${COMMIT_SHA})"
    CREATED_TAG="$LOCAL_TAG"
  else
    echo "Warning: working tree has uncommitted changes; skipping git tag ($LOCAL_TAG)." >&2
  fi
fi

echo ""
echo "Install complete: $EXT_BIN"
if [[ -n "$BACKUP_BIN" ]]; then
  echo "Rollback command: cp -p \"$BACKUP_BIN\" \"$EXT_BIN\""
fi
if [[ -n "$CREATED_TAG" ]]; then
  echo "Created tag: $CREATED_TAG"
  echo "Push tag with: git push origin \"$CREATED_TAG\""
fi
