#!/usr/bin/env bash
# Exercise the release transaction with fake profiles, switches and checks only.
set -euo pipefail
fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
source_script=$(realpath "$(dirname "$0")/apply-release.sh")
cd "$fixture"
mkdir -p store/{old,new,other}/bin store/new/sw/bin bin locks staging
export fixture
export PATH="$fixture/bin:$PATH"
cat >bin/nix-env <<'SH'
#!/bin/sh
set -eu
test "$2" = "$fixture/profile"
ln -sfn "$4" "$fixture/profile"
SH
cat >store/new/bin/switch-to-configuration <<'SH'
#!/bin/sh
ln -sfn "$(dirname "$(dirname "$0")")" "$fixture/current"
SH
cp store/new/bin/switch-to-configuration store/old/bin/
cat >store/new/sw/bin/harbordesk-check-release <<'SH'
#!/bin/sh
# The health check must still own the lock, including while reporting failure.
if flock -n "$fixture/locks/homestead-deploy.lock" true; then exit 10; fi
case "$scenario" in
  fail) exit 11 ;;
  superseded) ln -sfn "$fixture/store/other" "$fixture/profile"; exit 12 ;;
esac
SH
chmod +x bin/nix-env store/*/bin/switch-to-configuration store/new/sw/bin/harbordesk-check-release
sed -e "s|/nix/store/|$fixture/store/|g" -e "s|/run/lock|$fixture/locks|g" \
    -e "s|/run/current-system|$fixture/current|g" -e "s|/nix/var/nix/profiles/system|$fixture/profile|g" \
    "$source_script" >sandbox.sh
if grep -Eq '/nix/|/run/|/etc/nixos' sandbox.sh; then echo 'Unmapped path in release test' >&2; exit 1; fi
export TOPLEVEL="$fixture/store/new" PROD_TMP="$fixture/staging" PROD_REPO="$fixture/no-repo"
export MISSING_COUNT=0 SKIP_LEGACY_DB_CHECK=1 AUTO_ROLLBACK=1 REVISION=test HD_VERSION=test
for scenario in ok fail superseded; do
  export scenario
  ln -sfn "$fixture/store/old" "$fixture/current"
  ln -sfn "$fixture/store/old" "$fixture/profile"
  code=0
  bash sandbox.sh || code=$?
  case "$scenario" in
    ok) [[ "$code" == 0 && "$(readlink -f profile)" == "$fixture/store/new" ]] ;;
    fail) [[ "$code" == 11 && "$(readlink -f current)" == "$fixture/store/old" ]] ;;
    superseded) [[ "$code" == 12 && "$(readlink -f profile)" == "$fixture/store/other" ]] ;;
  esac
done
# Build a real local bundle and simulate a branch advancing after the build.
git init -q repo
export PROD_REPO="$fixture/repo"
git -C repo -c user.name=fixture -c user.email=fixture@example.invalid commit --allow-empty -qm baseline
REVISION=$(git -C repo rev-parse HEAD)
git -C repo -c user.name=fixture -c user.email=fixture@example.invalid commit --allow-empty -qm later
git -C repo bundle create "$PROD_TMP/repo.bundle" HEAD
git -C repo checkout -q --detach "$REVISION"
ln -sfn "$fixture/store/old" "$fixture/profile"
scenario=ok
if bash sandbox.sh; then echo 'Wrong bundle accepted' >&2; exit 1; fi
[[ "$(git -C repo rev-parse HEAD)" == "$REVISION" && "$(readlink -f profile)" == "$fixture/store/old" ]]
REVISION=$(git -C repo rev-parse FETCH_HEAD)
bash sandbox.sh
[[ "$(git -C repo rev-parse HEAD)" == "$REVISION" ]]
echo 'Release lock, bundle and rollback tests passed'
