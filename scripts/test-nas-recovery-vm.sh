#!/usr/bin/env bash
# Run on a dedicated VMware test guest only. Never switch the live profile.
set -euo pipefail
umask 077
test "$(systemd-detect-virt --vm)" = vmware || { echo '仅支持 VMware 测试机' >&2; exit 2; }
bin=$(realpath "${1:?需要 HarborDesk 可执行文件路径}")
test -x "$bin"
scripts=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
src="$scripts/../nixos/packages/harbordesk/src"
report=$(mktemp "${TMPDIR:-/var/tmp}/hd-drill-XXXXXX.log")
summary_json="${report%.log}.summary.json"
start=$SECONDS
phase=准备
iso_ok=false
iso_ver=$(tr -d '\r\n' < "$src/VERSION" 2>/dev/null || echo "")
git_rev=$(git -C "$src" rev-parse --short HEAD 2>/dev/null || echo "")
finish() {
  local rc=$?
  local elapsed=$((SECONDS-start))
  local ts
  ts=$(date -u +%FT%TZ)
  printf 'result=%s step=%s seconds=%s\n' "$rc" "$phase" "$elapsed" | tee -a "$report"
  printf '{"at":"%s","result":%d,"step":"%s","seconds":%d,"version":"%s","commit":"%s","isoOk":%s}\n' \
    "$ts" "$rc" "$phase" "$elapsed" "$iso_ver" "$git_rev" "$iso_ok" > "$summary_json"
  printf '演练报告 %s\n演练摘要 %s\n' "$report" "$summary_json"
}
trap finish EXIT
step() {
  phase=$1
  shift
  local before=$SECONDS
  printf '%s %s\n' "$(date -u +%FT%TZ)" "$phase" | tee -a "$report"
  "$@" 2>&1 | tee -a "$report"
  printf 'elapsed=%s\n' "$((SECONDS-before))" >> "$report"
}
check_iso() {
  local file=$1 hash commit version
  test -f "$file" && test -f "$file.release" || return 1
  hash=$(sed -n 's/^sha256=//p' "$file.release")
  version=$(sed -n 's/^version=//p' "$file.release")
  commit=$(sed -n 's/^commit=//p' "$file.release")
  [[ "$hash" =~ ^[0-9a-f]{64}$ && "$commit" =~ ^[0-9a-f]{7,64}$ ]] || return 1
  test "$version" = "$(tr -d '\r\n' < "$src/VERSION")" || return 1
  test "$hash" = "$(sha256sum < "$file" | cut -d' ' -f1)" || return 1
  if git -C "$src" rev-parse --verify HEAD >/dev/null 2>&1; then
    [[ "$(git -C "$src" rev-parse HEAD)" == "$commit"* ]] || return 1
  fi
  iso_ok=true
  printf 'verified version=%s commit=%s sha256=%s\n' "$version" "$commit" "$hash"
}
if [[ -n "${2:-}" ]]; then
  step 离线镜像 check_iso "$2"
else
  echo '未指定 ISO，略过镜像校验' | tee -a "$report"
fi
step 部署事务 bash "$scripts/test-apply-release.sh"
step 文件传输 bash "$scripts/test-harbordesk-vm.sh" "$bin"
step 工作台恢复 bash "$scripts/test-personal-recovery-vm.sh" "$bin"
if [[ "${HD_PERSONAL_VM:-0}" = 1 ]]; then
  cd "$src"
  step 文件与应用 go test -count=1 -v ./internal/server ./internal/stackpier ./internal/fileshelf/api -run '^(TestOps|TestPersonal|TestSharePolicyAndUploadIsolation|TestShareRangeDownloadQuota)'
fi
phase=完成
