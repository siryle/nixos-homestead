{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.harbordesk;
  adminName = homestead.admin.name;
  storageMount = homestead.storage.mountPoint;
  harbordeskPkg = cfg.package;
  dataPath = if cfg.dataDir != null then cfg.dataDir else "${storageMount}/system/harbordesk";
  alertEnqueue = cfg.alertEnqueueScript;
  legacyDataPath = "${storageMount}/appdata/harbordesk";
  stateDir = "${dataPath}/syshelper";
  socketDir = "/run/harbordesk-syshelper";
  socketPath = "${socketDir}/helper.sock";
  flakeRoot = "/etc/nixos/nixos-homestead";
  flakeAttr = cfg.flakeAttr;
  ssd = homestead.ssdData;
  ssdEnabled = homestead.storage.enable && ssd.enable;
  dataOnSsd = ssdEnabled && (dataPath == ssd.mountPoint || lib.hasPrefix "${ssd.mountPoint}/" dataPath);
  storageDeps = [ "homelab-storage-ready.service" ] ++ lib.optional dataOnSsd "homelab-data-ssd-ready.service";

  # Pre-create dataPath with admin ownership (0770) and stateDir as root (0750) before
  # harbordesk-storage-mount runs `harbordesk-syshelper -mount-all`, preventing root:root
  # ownership inversion on fresh empty data disks.
  prepareSyshelperDirs = pkgs.writeShellScript "harbordesk-prepare-syshelper-dirs" ''
    set -eu
    data_dir=${lib.escapeShellArg dataPath}
    state_dir=${lib.escapeShellArg stateDir}
    data_parent="$(${pkgs.coreutils}/bin/dirname -- "$data_dir")"
    if [ "$data_parent" != "/" ] && [ ! -d "$data_parent" ]; then
      ${pkgs.coreutils}/bin/install -d -m 0755 -- "$data_parent"
    fi
    if [ ! -d "$data_dir" ]; then
      ${pkgs.coreutils}/bin/install -d -m 0770 -o ${lib.escapeShellArg adminName} -g ${lib.escapeShellArg adminName} -- "$data_dir"
    fi
    if [ ! -d "$state_dir" ]; then
      ${pkgs.coreutils}/bin/install -d -m 0750 -o root -g root -- "$state_dir"
    fi
  '';

  protectPaths = lib.concatStringsSep "," (lib.unique (
    [
      dataPath
      "${storageMount}/system"
      legacyDataPath
      "/var/lib/harbordesk"
    ] ++ lib.optional (homestead.storage.enable && ssd.enable) "${ssd.mountPoint}/docker"
  ));

  # Fixed allowlisted wrapper executed inside a detached transient systemd unit
  # (`harbordesk-nixos-job.service`) so `nixos-rebuild switch` survives restarts
  # of both `harbordesk` and `harbordesk-syshelper`.
  nixosActionScript = pkgs.writeShellApplication {
    name = "harbordesk-nixos-action";
    runtimeInputs = with pkgs; [
      bash
      coreutils
      gawk
      git
      gnugrep
      gnused
      jq
      nix
      nixos-rebuild
      nvd
      openssh
      systemd
      util-linux
    ];
    text = ''
      set -uo pipefail

      MODE="''${1:-}"
      ARG="''${2:-}"
      JOB_ID="''${HARBORDESK_JOB_ID:-manual}"
      STATE_DIR="''${HARBORDESK_STATE_DIR:-${stateDir}}"
      FLAKE_ROOT="''${HARBORDESK_FLAKE_ROOT:-${flakeRoot}}"
      FLAKE_ATTR="''${HARBORDESK_FLAKE_ATTR:-${flakeAttr}}"
      STORAGE_MP="${storageMount}"
      SSD_MP="${if ssdEnabled then ssd.mountPoint else ""}"
      STATE_FILE="$STATE_DIR/nixos-job.json"
      LOG_FILE="$STATE_DIR/nixos-job.log"
      STARTED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
      RESULT_PATH=""
      DIFF_SUMMARY=""
      PREFLIGHT_WARNINGS_JSON="[]"
      TARGET_GEN=0
      CURRENT_STAGE="init"
      _HD_PREVIEW_DIR=""
      _HD_FLAKE_FILE=""
      _HD_LOCK_FILE=""
      _HD_FLAKE_BAK=""
      _HD_LOCK_BAK=""
      _HD_LOCK_EXISTED=0
      _HD_FLAKE_OWNER=""
      _HD_FLAKE_MODE=""
      _HD_LOCK_OWNER=""
      _HD_LOCK_MODE=""
      _HD_RESTORED=0

      case "$STATE_DIR" in
        "$STORAGE_MP"|"$STORAGE_MP"/*)
          if ! mountpoint -q -- "$STORAGE_MP"; then
            echo "ERROR: Storage mount $STORAGE_MP is not mounted; refusing to create $STATE_DIR on root filesystem." >&2
            exit 1
          fi
          ;;
      esac
      if [ -n "$SSD_MP" ]; then
        case "$STATE_DIR" in
          "$SSD_MP"|"$SSD_MP"/*)
            if ! mountpoint -q -- "$SSD_MP"; then
              echo "ERROR: SSD storage mount $SSD_MP is not mounted; refusing to create $STATE_DIR on root filesystem." >&2
              exit 1
            fi
            ;;
        esac
      fi
      mkdir -p "$STATE_DIR"
      touch "$LOG_FILE"
      exec >> "$LOG_FILE" 2>&1

      export SSL_CERT_FILE="/etc/ssl/certs/ca-certificates.crt"

      write_state() {
        local status="$1" stage="$2" err_msg="$3" exit_code="$4" finished_at="$5"
        local tmp="$STATE_FILE.tmp.$$"
        jq -n \
          --arg id "$JOB_ID" \
          --arg mode "$MODE" \
          --arg status "$status" \
          --arg stage "$stage" \
          --arg startedAt "$STARTED_AT" \
          --arg finishedAt "$finished_at" \
          --arg err "$err_msg" \
          --arg resultPath "$RESULT_PATH" \
          --arg diffSummary "$DIFF_SUMMARY" \
          --arg unit "harbordesk-nixos-job.service" \
          --argjson targetGen "$TARGET_GEN" \
          --argjson preflight "$PREFLIGHT_WARNINGS_JSON" \
          --arg exitCode "$exit_code" \
          '{
            id: $id,
            mode: $mode,
            status: $status,
            stage: $stage,
            startedAt: $startedAt,
            unit: $unit
          }
          + (if $finishedAt != "" then {finishedAt: $finishedAt} else {} end)
          + (if $err != "" then {error: $err} else {} end)
          + (if $resultPath != "" then {resultPath: $resultPath} else {} end)
          + (if $diffSummary != "" then {diffSummary: $diffSummary} else {} end)
          + (if ($preflight | length) > 0 then {preflightWarnings: $preflight} else {} end)
          + (if $targetGen > 0 then {targetGen: $targetGen} else {} end)
          + (if $exitCode != "" then {exitCode: ($exitCode | tonumber)} else {} end)' > "$tmp"
        chmod 0640 "$tmp"
        mv "$tmp" "$STATE_FILE"
      }

      should_emit_alert() {
        case "$MODE" in
          update|update_switch|pull_switch|switch|set_channel|rollback|switch-gen|gc)
            return 0
            ;;
          *)
            return 1
            ;;
        esac
      }

      emit_alert() {
        local severity="$1" title="$2" body="$3"
        if ! should_emit_alert; then
          return 0
        fi
        ${alertEnqueue} "nixos" "nixosUpgrade" "$severity" "$title" "$body" "nixos:$MODE" "false" "1" || true
      }

      fail() {
        local code="''${1:-1}" msg="''${2:-操作失败}"
        echo "[ERROR] $msg"
        write_state "error" "$CURRENT_STAGE" "$msg" "$code" "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        emit_alert "critical" "NixOS $MODE failed ($CURRENT_STAGE)" "$msg"
        exit "$code"
      }

      append_preflight_warning() {
        local msg="$1"
        echo "[PREFLIGHT WARNING] $msg"
        local updated
        if updated="$(jq -c --arg m "$msg" '. + [$m]' <<< "$PREFLIGHT_WARNINGS_JSON" 2>/dev/null)"; then
          PREFLIGHT_WARNINGS_JSON="$updated"
        fi
      }

      collect_preflight_warnings() {
        local target_channel="''${1:-}"
        PREFLIGHT_WARNINGS_JSON="[]"
        echo "=== preflight checks ==="

        # 1. Root filesystem free space check (< 10 GiB warning).
        local free_mb free_gb
        free_mb="$(df -Pm / 2>/dev/null | awk 'NR==2 {print $4}' || true)"
        if [[ "$free_mb" =~ ^[0-9]+$ ]]; then
          free_gb="$(awk -v m="$free_mb" 'BEGIN {printf "%.1f", m/1024}')"
          echo "[PREFLIGHT] 根分区可用空间: ''${free_gb} GiB (''${free_mb} MiB)"
          if [ "$free_mb" -lt 10240 ]; then
            append_preflight_warning "根分区可用空间仅 ''${free_gb} GiB（''${free_mb} MiB），低于建议值 10 GiB，构建可能失败；建议先清理旧世代 (GC)。"
          fi
        fi

        # 2. Detect cross-major NixOS upgrade against /etc/os-release VERSION_ID.
        local current_ver="" target_ref="" is_cross_major=0 is_channel_upgrade=0
        if [ -r /etc/os-release ]; then
          current_ver="$(sed -nE 's/^VERSION_ID="?([0-9]+\.[0-9]+).*"?/\1/p' /etc/os-release | head -n1 || true)"
        fi
        if [ -n "$target_channel" ]; then
          target_ref="$target_channel"
          is_channel_upgrade=1
        elif [ -f "$FLAKE_ROOT/nixos/flake.nix" ]; then
          target_ref="$(sed -nE 's/.*inputs\.nixpkgs\.url[[:space:]]*=[[:space:]]*"github:NixOS\/nixpkgs\/([^"]+)".*/\1/p' "$FLAKE_ROOT/nixos/flake.nix" | head -n1 || true)"
        fi
        if [ "$MODE" = "update_switch" ] || [ "$MODE" = "update" ]; then
          is_channel_upgrade=1
        fi

        if [ -n "$current_ver" ] && [ -n "$target_ref" ]; then
          if [ "$target_ref" = "nixos-unstable" ]; then
            is_cross_major=1
          elif [[ "$target_ref" =~ ^nixos-([0-9]{2}\.(05|11))$ ]]; then
            local target_ver="''${BASH_REMATCH[1]}"
            if [ "$target_ver" != "$current_ver" ]; then
              is_cross_major=1
            fi
          fi
        fi

        local hd_default_nix="$FLAKE_ROOT/nixos/packages/harbordesk/default.nix"
        local go_override_mode="none"
        if [ -f "$hd_default_nix" ] && grep -q 'go\.overrideAttrs' "$hd_default_nix"; then
          if grep -q 'lib\.versionOlder go\.version' "$hd_default_nix"; then
            go_override_mode="conditional"
          else
            go_override_mode="unconditional"
          fi
        fi

        if [ "$is_cross_major" -eq 1 ]; then
          append_preflight_warning "检测到跨大版本/通道变更（当前 ''${current_ver:-unknown} -> 目标 ''${target_ref}）：请勿修改 system.stateVersion（保持初始安装值）。"
          local lecoo_hint="若启用了 hardware.lecooEcHwmon，请确认 lecoo-ec-hwmon 内核模块兼容目标内核。"
          local host_settings="$FLAKE_ROOT/nixos/hosts/$FLAKE_ATTR/settings.nix"
          if [ -f "$host_settings" ] && grep -qE 'lecooEcHwmon[[:space:]]*=[[:space:]]*true' "$host_settings"; then
            lecoo_hint="当前主机已启用 hardware.lecooEcHwmon = true，请先验证 lecoo-ec-hwmon 内核模块能否在目标内核编译通过。"
          fi
          append_preflight_warning "$lecoo_hint"
          if [ "$go_override_mode" = "unconditional" ]; then
            append_preflight_warning "nixos/packages/harbordesk/default.nix 仍无条件包含 go.overrideAttrs 覆盖，跨大版本升级时请检查新 nixpkgs 的 Go 版本并确认补丁兼容。"
          elif [ "$go_override_mode" = "conditional" ]; then
            echo "[PREFLIGHT] nixos/packages/harbordesk/default.nix 使用条件 Go 覆盖（仅当 nixpkgs Go < 1.27.5 时生效）。"
          fi
        elif [ "$is_channel_upgrade" -eq 1 ]; then
          if [ "$go_override_mode" = "unconditional" ]; then
            append_preflight_warning "提示：nixos/packages/harbordesk/default.nix 仍无条件包含 go.overrideAttrs，若新 nixpkgs 自带 Go >= 1.27.5 可评估移除以减少构建时间。"
          elif [ "$go_override_mode" = "conditional" ]; then
            echo "[PREFLIGHT] nixos/packages/harbordesk/default.nix 使用条件 Go 覆盖（仅当 nixpkgs Go < 1.27.5 时生效）。"
          fi
        fi
      }

      capture_nvd_diff() {
        local target_path="$1"
        CURRENT_STAGE="diff"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== 预构建变更预览（仅列出单元文件差异，实际重启取决于激活策略） ==="
        local unit key old new
        for key in kernel kernel-modules initrd; do
          old="$(readlink -f "/run/current-system/$key" || true)"
          new="$(readlink -f "$target_path/$key" || true)"
          if [ "$old" != "$new" ]; then
            echo "[$key] $old -> $new"
          fi
        done
        for unit in /run/current-system/etc/systemd/system/*.service "$target_path"/etc/systemd/system/*.service; do
          key="$(basename "$unit")"
          old="/run/current-system/etc/systemd/system/$key"
          new="$target_path/etc/systemd/system/$key"
          if [ "$unit" = "$old" ]; then
            if [ ! -e "$new" ]; then
              echo "[移除] $key"
            elif [ "$(readlink -f "$old" || true)" != "$(readlink -f "$new" || true)" ]; then
              echo "[变更] $key"
            fi
          elif [ ! -e "$old" ] && [ -e "$new" ]; then
            echo "[新增] $key"
          fi
        done
        echo "=== nvd diff /run/current-system $target_path ==="
        local diff_file="$STATE_DIR/nixos-last-diff.txt"
        if nvd diff /run/current-system "$target_path" > "$diff_file" 2>&1; then
          cat "$diff_file"
          local total_lines
          total_lines="$(wc -l < "$diff_file" | tr -d '[:space:]')"
          if [ "''${total_lines:-0}" -le 60 ]; then
            DIFF_SUMMARY="$(< "$diff_file")"
          else
            DIFF_SUMMARY="$(awk '
              NR <= 3 || /^(Version changes|Added packages|Removed packages|Closure size|Disk usage)/ || /(^|[^A-Za-z0-9_-])(linux|systemd|docker|samba|harbordesk|go)([^A-Za-z0-9_-]|$)/ {
                print
                n++
                if (n >= 58) exit
              }
            ' "$diff_file")"
            if [ -z "$DIFF_SUMMARY" ]; then
              DIFF_SUMMARY="$(head -n 60 "$diff_file")"
            else
              DIFF_SUMMARY="$(printf '%s\n...(truncated, %s lines total; see nixos-last-diff.txt)' "$DIFF_SUMMARY" "$total_lines")"
            fi
          fi
        fi
      }

      run_git_pull() {
        CURRENT_STAGE="pull"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        if [ ! -d "$FLAKE_ROOT/.git" ]; then
          fail 1 "$FLAKE_ROOT 不是 Git 仓库，请先初始化后再执行 git pull"
        fi
        local dirty
        dirty="$(git -c "safe.directory=$FLAKE_ROOT" -C "$FLAKE_ROOT" status --porcelain -uno)"
        if [ -n "$dirty" ]; then
          echo "$dirty"
          fail 1 "仓库存在未提交的受跟踪文件改动，已中止 git pull"
        fi
        echo "=== git pull --ff-only ($FLAKE_ROOT) ==="
        if ! git -c "safe.directory=$FLAKE_ROOT" -C "$FLAKE_ROOT" pull --ff-only; then
          fail 1 "git pull --ff-only 失败"
        fi
      }

      _HD_UPDATE_LOCK_BAK=""
      _HD_UPDATE_LOCK_EXISTED=0
      _HD_UPDATE_LOCK_OWNER=""
      _HD_UPDATE_LOCK_MODE=""

      restore_update_lock() {
        local lock_file="$FLAKE_ROOT/nixos/flake.lock"
        if [ "$_HD_UPDATE_LOCK_EXISTED" -eq 1 ] && [ -n "$_HD_UPDATE_LOCK_BAK" ] && [ -f "$_HD_UPDATE_LOCK_BAK" ]; then
          cp -p "$_HD_UPDATE_LOCK_BAK" "$lock_file" 2>/dev/null || true
          [ -n "$_HD_UPDATE_LOCK_OWNER" ] && chown "$_HD_UPDATE_LOCK_OWNER" "$lock_file" 2>/dev/null || true
          [ -n "$_HD_UPDATE_LOCK_MODE" ] && chmod "$_HD_UPDATE_LOCK_MODE" "$lock_file" 2>/dev/null || true
          rm -f "$_HD_UPDATE_LOCK_BAK"
          _HD_UPDATE_LOCK_BAK=""
          _HD_UPDATE_LOCK_EXISTED=0
        elif [ "$_HD_UPDATE_LOCK_EXISTED" -eq 0 ] && [ "$_HD_UPDATE_LOCK_ACTIVE" -eq 1 ]; then
          rm -f "$lock_file" 2>/dev/null || true
          _HD_UPDATE_LOCK_ACTIVE=0
        fi
      }

      _HD_UPDATE_LOCK_ACTIVE=0

      clear_update_lock_backup() {
        if [ -n "$_HD_UPDATE_LOCK_BAK" ]; then
          rm -f "$_HD_UPDATE_LOCK_BAK"
          _HD_UPDATE_LOCK_BAK=""
        fi
        _HD_UPDATE_LOCK_EXISTED=0
        _HD_UPDATE_LOCK_ACTIVE=0
      }

      run_flake_update() {
        local keep_backup="''${1:-0}"
        CURRENT_STAGE="update"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== nix flake update ($FLAKE_ROOT/nixos) ==="
        local lock_file="$FLAKE_ROOT/nixos/flake.lock"
        local before_hash=""
        local after_hash=""
        _HD_UPDATE_LOCK_BAK=""
        _HD_UPDATE_LOCK_EXISTED=0
        _HD_UPDATE_LOCK_ACTIVE=1
        _HD_UPDATE_LOCK_OWNER=""
        _HD_UPDATE_LOCK_MODE=""
        if [ -f "$lock_file" ]; then
          _HD_UPDATE_LOCK_EXISTED=1
          _HD_UPDATE_LOCK_OWNER="$(stat -c '%u:%g' "$lock_file" 2>/dev/null || true)"
          _HD_UPDATE_LOCK_MODE="$(stat -c '%a' "$lock_file" 2>/dev/null || true)"
          before_hash="$(sha256sum "$lock_file" | awk '{print $1}')"
          _HD_UPDATE_LOCK_BAK="$(mktemp)"
          cp -p "$lock_file" "$_HD_UPDATE_LOCK_BAK"
        fi
        if ! nix --extra-experimental-features 'nix-command flakes' flake update --flake "path:$FLAKE_ROOT/nixos"; then
          restore_update_lock
          fail 1 "nix flake update 失败（已恢复原 flake.lock）"
        fi
        if [ -f "$lock_file" ]; then
          [ -n "$_HD_UPDATE_LOCK_OWNER" ] && chown "$_HD_UPDATE_LOCK_OWNER" "$lock_file" 2>/dev/null || true
          [ -n "$_HD_UPDATE_LOCK_MODE" ] && chmod "$_HD_UPDATE_LOCK_MODE" "$lock_file" 2>/dev/null || true
          after_hash="$(sha256sum "$lock_file" | awk '{print $1}')"
        fi
        if [ "$keep_backup" != "1" ]; then
          clear_update_lock_backup
        fi
        if [ -n "$before_hash" ] && [ "$before_hash" = "$after_hash" ] && [ -f "$FLAKE_ROOT/nixos/flake.nix" ]; then
          if grep -qE 'inputs\.nixpkgs\.url[[:space:]]*=[[:space:]]*"github:NixOS/nixpkgs/[0-9a-fA-F]{40}"' "$FLAKE_ROOT/nixos/flake.nix"; then
            echo "[NOTE] nixos/flake.nix 已将 nixpkgs 固定到具体 commit SHA，flake.lock 未发生变化；如需升级系统或内核，请先在 Git 中更新 commit SHA。"
          fi
        fi
      }

      run_build() {
        collect_preflight_warnings ""
        CURRENT_STAGE="build"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== nixos-rebuild build (path:$FLAKE_ROOT/nixos#$FLAKE_ATTR) ==="
        local build_out
        if ! build_out="$(nix --extra-experimental-features 'nix-command flakes' build --no-link --print-out-paths --no-write-lock-file "path:$FLAKE_ROOT/nixos#nixosConfigurations.$FLAKE_ATTR.config.system.build.toplevel")"; then
          fail 1 "NixOS 预构建或测试校验失败"
        fi
        RESULT_PATH="$(printf '%s\n' "$build_out" | tail -n1)"
        echo "Built: $RESULT_PATH"
        capture_nvd_diff "$RESULT_PATH"
      }

      cleanup_preview_dir() {
        if [ -n "$_HD_PREVIEW_DIR" ] && [ -d "$_HD_PREVIEW_DIR" ]; then
          rm -rf "$_HD_PREVIEW_DIR"
        fi
        _HD_PREVIEW_DIR=""
      }

      restore_flake_files() {
        if [ "$_HD_RESTORED" -eq 1 ]; then
          return 0
        fi
        _HD_RESTORED=1
        trap - EXIT INT TERM
        if [ -n "$_HD_FLAKE_BAK" ] && [ -f "$_HD_FLAKE_BAK" ] && [ -n "$_HD_FLAKE_FILE" ]; then
          cp -p "$_HD_FLAKE_BAK" "$_HD_FLAKE_FILE"
          [ -n "$_HD_FLAKE_OWNER" ] && chown "$_HD_FLAKE_OWNER" "$_HD_FLAKE_FILE" 2>/dev/null || true
          [ -n "$_HD_FLAKE_MODE" ] && chmod "$_HD_FLAKE_MODE" "$_HD_FLAKE_FILE" 2>/dev/null || true
        fi
        if [ "$_HD_LOCK_EXISTED" -eq 1 ]; then
          if [ -n "$_HD_LOCK_BAK" ] && [ -f "$_HD_LOCK_BAK" ] && [ -n "$_HD_LOCK_FILE" ]; then
            cp -p "$_HD_LOCK_BAK" "$_HD_LOCK_FILE"
            [ -n "$_HD_LOCK_OWNER" ] && chown "$_HD_LOCK_OWNER" "$_HD_LOCK_FILE" 2>/dev/null || true
            [ -n "$_HD_LOCK_MODE" ] && chmod "$_HD_LOCK_MODE" "$_HD_LOCK_FILE" 2>/dev/null || true
          fi
        elif [ -n "$_HD_LOCK_FILE" ]; then
          rm -f "$_HD_LOCK_FILE"
        fi
        [ -n "$_HD_FLAKE_BAK" ] && rm -f "$_HD_FLAKE_BAK"
        [ -n "$_HD_LOCK_BAK" ] && rm -f "$_HD_LOCK_BAK"
        _HD_FLAKE_BAK=""
        _HD_LOCK_BAK=""
      }

      run_set_channel() {
        local target_channel="$1"
        local do_switch="$2"
        if ! [[ "$target_channel" =~ ^(nixos-[0-9]{2}\.(05|11)|nixos-unstable)$ ]]; then
          fail 1 "不支持的 NixOS 通道名称: $target_channel"
        fi
        _HD_FLAKE_FILE="$FLAKE_ROOT/nixos/flake.nix"
        _HD_LOCK_FILE="$FLAKE_ROOT/nixos/flake.lock"
        if [ ! -f "$_HD_FLAKE_FILE" ]; then
          fail 1 "未找到 $_HD_FLAKE_FILE"
        fi
        if ! grep -qE 'inputs\.nixpkgs\.url[[:space:]]*=[[:space:]]*"github:NixOS/nixpkgs/[^"]+"' "$_HD_FLAKE_FILE"; then
          fail 1 "未能在 flake.nix 中识别 inputs.nixpkgs.url（仅支持 github:NixOS/nixpkgs/...）"
        fi

        collect_preflight_warnings "$target_channel"
        CURRENT_STAGE="update"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== Switching NixOS nixpkgs input to github:NixOS/nixpkgs/$target_channel ==="

        # Preview builds run inside an isolated temporary copy so the live repo is never modified.
        if [ "$do_switch" != "1" ]; then
          trap cleanup_preview_dir EXIT INT TERM
          _HD_PREVIEW_DIR="$(mktemp -d)"
          cp -a "$FLAKE_ROOT/nixos/." "$_HD_PREVIEW_DIR/"
          chmod -R u+w "$_HD_PREVIEW_DIR"
          sed -i -E "s|(inputs\.nixpkgs\.url[[:space:]]*=[[:space:]]*\")github:NixOS/nixpkgs/[^\"]+(\")|\1github:NixOS/nixpkgs/''${target_channel}\2|" "$_HD_PREVIEW_DIR/flake.nix"

          if ! nix --extra-experimental-features 'nix-command flakes' flake update nixpkgs --flake "path:$_HD_PREVIEW_DIR"; then
            cleanup_preview_dir
            trap - EXIT INT TERM
            fail 1 "更新通道 $target_channel 失败（临时预览目录已清理，原仓库未改动）"
          fi

          CURRENT_STAGE="build"
          write_state "running" "$CURRENT_STAGE" "" "" ""
          echo "=== nixos-rebuild build (preview in temp copy) for channel $target_channel ==="
          local build_out
          if ! build_out="$(nix --extra-experimental-features 'nix-command flakes' build --no-link --print-out-paths --no-write-lock-file "path:$_HD_PREVIEW_DIR#nixosConfigurations.$FLAKE_ATTR.config.system.build.toplevel")"; then
            cleanup_preview_dir
            trap - EXIT INT TERM
            fail 1 "通道 $target_channel 预构建或测试校验失败（临时预览目录已清理，原仓库未改动）"
          fi
          RESULT_PATH="$(printf '%s\n' "$build_out" | tail -n1)"
          echo "Built: $RESULT_PATH"

          capture_nvd_diff "$RESULT_PATH"
          cleanup_preview_dir
          trap - EXIT INT TERM
          echo "[NOTE] 仅预构建预览完成；原 flake.nix 和 flake.lock 未被修改。确认无误后可执行切换。"
          return 0
        fi

        if [ -d "$FLAKE_ROOT/.git" ]; then
          local flake_dirty
          if ! flake_dirty="$(git -c "safe.directory=$FLAKE_ROOT" -C "$FLAKE_ROOT" status --porcelain -- nixos/flake.nix nixos/flake.lock)"; then
            fail 1 "无法检查 nixos/flake.nix 和 nixos/flake.lock 的 Git 状态，已中止通道切换。"
          fi
          if [ -n "$flake_dirty" ]; then
            echo "$flake_dirty"
            fail 1 "nixos/flake.nix 或 nixos/flake.lock 存在未提交改动，已中止通道切换以免覆盖本地修改。"
          fi
        fi

        _HD_RESTORED=0
        _HD_LOCK_EXISTED=0
        _HD_FLAKE_BAK=""
        _HD_LOCK_BAK=""
        _HD_FLAKE_OWNER="$(stat -c '%u:%g' "$_HD_FLAKE_FILE" 2>/dev/null || true)"
        _HD_FLAKE_MODE="$(stat -c '%a' "$_HD_FLAKE_FILE" 2>/dev/null || true)"
        _HD_FLAKE_BAK="$(mktemp)"
        cp -p "$_HD_FLAKE_FILE" "$_HD_FLAKE_BAK"
        if [ -f "$_HD_LOCK_FILE" ]; then
          _HD_LOCK_EXISTED=1
          _HD_LOCK_OWNER="$(stat -c '%u:%g' "$_HD_LOCK_FILE" 2>/dev/null || true)"
          _HD_LOCK_MODE="$(stat -c '%a' "$_HD_LOCK_FILE" 2>/dev/null || true)"
          _HD_LOCK_BAK="$(mktemp)"
          cp -p "$_HD_LOCK_FILE" "$_HD_LOCK_BAK"
        fi

        trap restore_flake_files EXIT INT TERM

        sed -i -E "s|(inputs\.nixpkgs\.url[[:space:]]*=[[:space:]]*\")github:NixOS/nixpkgs/[^\"]+(\")|\1github:NixOS/nixpkgs/''${target_channel}\2|" "$_HD_FLAKE_FILE"
        [ -n "$_HD_FLAKE_OWNER" ] && chown "$_HD_FLAKE_OWNER" "$_HD_FLAKE_FILE" 2>/dev/null || true
        [ -n "$_HD_FLAKE_MODE" ] && chmod "$_HD_FLAKE_MODE" "$_HD_FLAKE_FILE" 2>/dev/null || true

        if ! nix --extra-experimental-features 'nix-command flakes' flake update nixpkgs --flake "path:$FLAKE_ROOT/nixos"; then
          restore_flake_files
          fail 1 "更新通道 $target_channel 失败（已恢复原 flake.nix 和 flake.lock）"
        fi
        if [ -f "$_HD_LOCK_FILE" ]; then
          [ -n "$_HD_LOCK_OWNER" ] && chown "$_HD_LOCK_OWNER" "$_HD_LOCK_FILE" 2>/dev/null || true
          [ -n "$_HD_LOCK_MODE" ] && chmod "$_HD_LOCK_MODE" "$_HD_LOCK_FILE" 2>/dev/null || true
        fi

        CURRENT_STAGE="build"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== nixos-rebuild build for channel $target_channel ==="
        local build_out
        if ! build_out="$(nix --extra-experimental-features 'nix-command flakes' build --no-link --print-out-paths --no-write-lock-file "path:$FLAKE_ROOT/nixos#nixosConfigurations.$FLAKE_ATTR.config.system.build.toplevel")"; then
          restore_flake_files
          fail 1 "通道 $target_channel 预构建或测试校验失败（已恢复原 flake.nix 和 flake.lock）"
        fi
        RESULT_PATH="$(printf '%s\n' "$build_out" | tail -n1)"
        echo "Built: $RESULT_PATH"

        capture_nvd_diff "$RESULT_PATH"

        CURRENT_STAGE="switch"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== nixos-rebuild switch for channel $target_channel ==="
        if ! switch_checked; then
          restore_flake_files
          fail 1 "切换至通道 $target_channel 失败（已恢复原 flake.nix 和 flake.lock）"
        fi
        RESULT_PATH="$(readlink -f /run/current-system)"
        trap - EXIT INT TERM
        [ -n "$_HD_FLAKE_BAK" ] && rm -f "$_HD_FLAKE_BAK"
        [ -n "$_HD_LOCK_BAK" ] && rm -f "$_HD_LOCK_BAK"
        _HD_FLAKE_BAK=""
        _HD_LOCK_BAK=""
        echo "[NOTE] 已切换至通道 $target_channel。nixos/flake.nix 和 nixos/flake.lock 存在未提交改动，请确认后在 Git 中提交以免后续 git pull 冲突。"
      }

      switch_checked() {
        local previous current profile
        profile=/nix/var/nix/profiles/system
        previous="$(readlink -f /run/current-system)" || return 1
        if nixos-rebuild switch --no-write-lock-file --flake "path:$FLAKE_ROOT/nixos#$FLAKE_ATTR"; then
          return 0
        fi
        current="$(readlink -f "$profile" || true)"
        # Never undo an unrelated change made outside this job.
        if [ "$current" != "$previous" ] && [ "$current" = "$RESULT_PATH" ] && [ -x "$previous/bin/switch-to-configuration" ]; then
          echo "[WARN] 激活失败，尝试恢复 $previous"
          if ! nix-env -p "$profile" --set "$previous" || ! "$previous/bin/switch-to-configuration" switch; then
            echo "[ERROR] 自动恢复未完成，请从引导菜单选择原世代"
          fi
        fi
        return 1
      }

      run_switch() {
        CURRENT_STAGE="switch"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== nixos-rebuild switch (path:$FLAKE_ROOT/nixos#$FLAKE_ATTR) ==="
        if ! switch_checked; then
          fail 1 "nixos-rebuild switch 失败"
        fi
        RESULT_PATH="$(readlink -f /run/current-system)"
      }

      case "$MODE" in
        pull|update|build|pull_build|pull_switch|update_switch|switch|set_channel_build|set_channel|rollback|switch-gen|gc)
          mkdir -p /run/lock
          exec 9>/run/lock/homestead-deploy.lock
          flock -n 9 || fail 1 "另一项系统部署/升级任务正在进行"
          ;;
      esac

      case "$MODE" in
        pull)
          run_git_pull
          ;;
        update)
          run_flake_update
          ;;
        build)
          run_build
          ;;
        pull_build)
          run_git_pull
          run_build
          ;;
        pull_switch)
          run_git_pull
          run_build
          run_switch
          ;;
        update_switch)
          trap restore_update_lock EXIT INT TERM
          run_flake_update "1"
          run_build
          run_switch
          trap - EXIT INT TERM
          clear_update_lock_backup
          ;;
        switch)
          run_build
          run_switch
          ;;
        set_channel_build)
          run_set_channel "$ARG" "0"
          ;;
        set_channel)
          run_set_channel "$ARG" "1"
          ;;
        rollback)
          CURRENT_STAGE="rollback"
          write_state "running" "$CURRENT_STAGE" "" "" ""
          echo "=== nixos-rebuild switch --rollback ==="
          if ! nixos-rebuild switch --rollback; then
            fail 1 "回滚上一世代失败"
          fi
          RESULT_PATH="$(readlink -f /run/current-system)"
          ;;
        switch-gen)
          if ! [[ "$ARG" =~ ^[0-9]+$ ]]; then
            fail 1 "世代编号无效: $ARG"
          fi
          TARGET_GEN="$ARG"
          CURRENT_STAGE="rollback"
          write_state "running" "$CURRENT_STAGE" "" "" ""
          if [ ! -e "/nix/var/nix/profiles/system-''${TARGET_GEN}-link" ]; then
            fail 1 "系统世代 #$TARGET_GEN 不存在"
          fi
          prev_gen="$(readlink /nix/var/nix/profiles/system 2>/dev/null || true)"
          echo "=== switch to generation #$TARGET_GEN ==="
          if ! nix-env -p /nix/var/nix/profiles/system --switch-generation "$TARGET_GEN"; then
            fail 1 "切换 profile 至世代 #$TARGET_GEN 失败"
          fi
          if ! /nix/var/nix/profiles/system/bin/switch-to-configuration switch; then
            if [ -n "$prev_gen" ] && [[ "$prev_gen" =~ ^system-([0-9]+)-link$ ]]; then
              echo "[WARN] 激活失败，正在恢复 profile 链接并重新激活世代 #''${BASH_REMATCH[1]}"
              nix-env -p /nix/var/nix/profiles/system --switch-generation "''${BASH_REMATCH[1]}" || true
              /nix/var/nix/profiles/system/bin/switch-to-configuration switch || true
            elif [ -n "$prev_gen" ] && [ -e "/nix/var/nix/profiles/$prev_gen" ]; then
              echo "[WARN] 激活失败，正在恢复 profile 链接并重新激活 $prev_gen"
              nix-env -p /nix/var/nix/profiles/system --set "/nix/var/nix/profiles/$prev_gen" || true
              /nix/var/nix/profiles/system/bin/switch-to-configuration switch || true
            fi
            fail 1 "激活世代 #$TARGET_GEN 失败"
          fi
          RESULT_PATH="$(readlink -f /run/current-system)"
          ;;
        gc)
          if ! [[ "$ARG" =~ ^[0-9]+$ ]] || [ "$ARG" -lt 1 ] || [ "$ARG" -gt 365 ]; then
            fail 1 "保留天数无效: $ARG"
          fi
          CURRENT_STAGE="gc"
          write_state "running" "$CURRENT_STAGE" "" "" ""
          echo "=== nix-collect-garbage --delete-older-than ''${ARG}d ==="
          if ! nix-collect-garbage --delete-older-than "''${ARG}d"; then
            fail 1 "清理旧世代失败"
          fi
          echo "=== refresh boot menu ==="
          /run/current-system/bin/switch-to-configuration boot || true
          ;;
        *)
          fail 1 "不支持的动作: $MODE"
          ;;
      esac

      echo "=== completed ($MODE) ==="
      write_state "success" "done" "" "0" "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
      emit_alert "info" "NixOS $MODE completed" "Action $MODE completed successfully (result: ''${RESULT_PATH:-n/a})."
    '';
  };
in
lib.mkIf (homestead.storage.enable && cfg.enable) {
  environment.systemPackages = with pkgs; [
    smartmontools
    gptfdisk
    mergerfs
    fuse3
    nvd
  ];

  # Only create top-level mount staging directories here. Do NOT create
  # ${stateDir} via tmpfiles because it lives on /srv/storage and would write
  # into the root filesystem before srv-storage.mount completes; syshelper
  # creates its state subdirectories after homelab-storage-ready.service starts.
  systemd.tmpfiles.rules = [
    "d /srv/pools 0755 root root -"
    "d /mnt 0755 root root -"
  ];

  systemd.services.harbordesk-syshelper = {
    description = "HarborDesk restricted privileged host helper";
    wantedBy = [ "multi-user.target" ] ++ storageDeps;
    requires = storageDeps;
    after = [ "local-fs.target" "NetworkManager.service" "harbordesk-storage-mount.service" ] ++ storageDeps;
    bindsTo = storageDeps;

    path = with pkgs; [
      config.services.samba.package
      networkmanager
      smartmontools
      ntfs3g
      exfatprogs
      dosfstools
      btrfs-progs
      psmisc
      hdparm
      iptables
      gptfdisk
      util-linux
      e2fsprogs
      xfsprogs
      mergerfs
      fuse3
      iproute2
      systemd
      coreutils
      procps
      nix
      nixos-rebuild
      nvd
      git
    ];

    environment = {
      HD_STORAGE_UUID = if homestead.storage.uuid != null then lib.toLower homestead.storage.uuid else "";
      HD_RECYCLE_DIR = if homestead.samba.recycle.enable then homestead.samba.recycle.dirName else "";
      HD_DOCKER_ROOT = if ssd.enable then "${ssd.mountPoint}/docker" else "/var/lib/docker";
      HD_SAMBA_ENABLE = if (homestead.storage.enable && homestead.samba.enable) then "1" else "0";
      HARBORDESK_ALLOWED_UIDS = "0,${toString homestead.admin.uid}";
    };

    serviceConfig = {
      Type = "simple";
      User = "root";
      Group = "root";
      StateDirectory = "harbordesk-media";
      StateDirectoryMode = "0700";
      RuntimeDirectory = "harbordesk-syshelper";
      RuntimeDirectoryMode = "0750";
      ExecStart = lib.escapeShellArgs [
        "${harbordeskPkg}/bin/harbordesk-syshelper"
        "-socket" socketPath
        "-group" adminName
        "-state-dir" stateDir
        "-data-dir" dataPath
        "-protect-paths" protectPaths
        "-flake-root" flakeRoot
        "-flake-attr" flakeAttr
        "-system-action" "${nixosActionScript}/bin/harbordesk-nixos-action"
      ];
      Restart = "on-failure";
      RestartSec = "3s";
      UMask = "0027";
      PrivateTmp = true;
      ProtectHome = true;
      ProtectHostname = true;
      ProtectClock = true;
      ProtectKernelModules = true;
      ProtectKernelLogs = true;
      ProtectControlGroups = true;
      LockPersonality = true;
      RestrictRealtime = true;
      RestrictSUIDSGID = true;
      SystemCallArchitectures = "native";
      ProtectSystem = "strict";
      # homestead.storage.mountPoint is required so smb_linux.go can create and chown
      # new SMB share directories under /srv/storage/<share>.
      ReadWritePaths = lib.unique ([
        "-${dataPath}"
        "-${stateDir}"
        storageMount
        "-/srv/pools"
        "-/mnt"
        "-/etc/NetworkManager/system-connections"
        "-/var/lib/samba"
        "-/run/samba"
        "-/run/harbordesk-macvlan"
        "/run/harbordesk-syshelper"
      ] ++ lib.optional dataOnSsd ssd.mountPoint);
    };
  };

  # Restore initialized disks and trusted fixed partitions before their consumers.
  systemd.services.harbordesk-storage-mount = {
    description = "Mount HarborDesk managed UUID data disks";
    environment.HD_STORAGE_UUID = if homestead.storage.uuid != null then lib.toLower homestead.storage.uuid else "";
    wantedBy = [ "multi-user.target" ] ++ storageDeps;
    requires = storageDeps;
    after = [ "local-fs.target" "systemd-udev-settle.service" ] ++ storageDeps;
    before = [ "samba-smbd.service" "docker.service" "harbordesk-syshelper.service" "harbordesk.service" ];
    bindsTo = storageDeps;

    path = with pkgs; [
      util-linux
      ntfs3g
      btrfs-progs
      e2fsprogs
      xfsprogs
      mergerfs
      fuse3
      systemd
      coreutils
    ];

    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      StateDirectory = "harbordesk-media";
      StateDirectoryMode = "0700";
      ExecStartPre = "${prepareSyshelperDirs}";
      ExecStart = lib.escapeShellArgs [
        "${harbordeskPkg}/bin/harbordesk-syshelper"
        "-state-dir" stateDir
        "-group" adminName
        "-mount-all"
      ];
      # Baseline hardening; mount/mergerfs requires root and CAP_SYS_ADMIN so
      # ProtectSystem/PrivateDevices/CapabilityBoundingSet are intentionally omitted.
      ProtectHome = true;
      PrivateTmp = true;
      NoNewPrivileges = true;
    };
  };

  systemd.services.harbordesk = {
    environment.HARBORDESK_SYSHELPER_SOCKET = socketPath;
    # Ensure read-only network diagnostics (ip route, ss, ping) work natively.
    path = [
      pkgs.iproute2
      pkgs.iputils
    ];
  };
}
