#!/usr/bin/env bash
set -euo pipefail

tag=${GITHUB_REF_NAME:?}
repo=${GITHUB_REPOSITORY:?}
assets=(checksums.txt)
for platform in linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64 windows-arm64; do
  binary="gh-why-pending_${tag}_${platform}"
  if [[ "$platform" == windows-* ]]; then
    binary+=.exe
  fi
  assets+=("$binary")
done

# Compare file digests, including the manifest, with GitHub's metadata.
expected_assets=$(
  cd dist
  sha256sum -- "${assets[@]}" |
    awk '{print $2 "\tsha256:" $1}' |
    LC_ALL=C sort
)
(cd dist && sha256sum --strict --check checksums.txt)

verify_assets() {
  local actual_assets
  actual_assets=$(gh release view "$tag" --repo "$repo" --json assets \
    --jq '.assets | sort_by(.name)[] | [.name, .digest] | @tsv')
  if [[ "$actual_assets" != "$expected_assets" ]]; then
    printf 'GitHub release assets differ from the verified build.\n' >&2
    diff -u <(printf '%s\n' "$expected_assets") <(printf '%s\n' "$actual_assets") >&2 || true
    return 1
  fi
}

error_file=$(mktemp)
notes_file=$(mktemp)
trap 'rm -f -- "$error_file" "$notes_file"' EXIT
if release_state=$(gh release view "$tag" --repo "$repo" --json isDraft --jq .isDraft 2>"$error_file"); then
  if [[ "$release_state" == false ]]; then
    verify_assets
    exit 0
  fi
  if [[ "$release_state" != true ]]; then
    printf 'GitHub returned an unexpected release state.\n' >&2
    exit 1
  fi
else
  if ! grep -Fxq 'release not found' "$error_file"; then
    cat "$error_file" >&2
    exit 1
  fi
  options=(--draft --verify-tag --title "gh-why-pending $tag")
  if [[ "$tag" == *-* ]]; then
    options+=(--prerelease)
  fi
  if [[ -f CHANGELOG.md ]]; then
    awk -v heading="## $tag" '
      {sub(/\r$/, "")}
      /^## / {if (selected) exit; selected = ($0 == heading); next}
      selected
    ' CHANGELOG.md > "$notes_file"
  fi
  if grep -q '[^[:space:]]' "$notes_file"; then
    options+=(--notes-file "$notes_file")
  else
    options+=(--generate-notes)
  fi
  gh release create "$tag" --repo "$repo" "${options[@]}"
fi

upload_paths=("${assets[@]/#/dist/}")
gh release upload "$tag" --repo "$repo" --clobber -- "${upload_paths[@]}"
verify_assets
gh release edit "$tag" --repo "$repo" --draft=false
