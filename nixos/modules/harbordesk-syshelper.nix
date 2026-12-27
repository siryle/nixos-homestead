{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.harbordesk;
  adminName = homestead.admin.name;
  storageMount = homestead.storage.mountPoint;
  harbordeskPkg = pkgs.callPackage ../packages/harbordesk { };
  dataPath = "${storageMount}/appdata/harbordesk";
  stateDir = "${dataPath}/syshelper";
  socketDir = "/run/harbordesk-syshelper";
  socketPath = "${socketDir}/helper.sock";
  flakeRoot = "/etc/nixos/nixos-homestead";
  flakeAttr = cfg.flakeAttr;
  ssd = homestead.ssdData;

  protectPaths = lib.concatStringsSep "," (
    [ dataPath ] ++ lib.optional (homestead.storage.enable && ssd.enable) "${ssd.mountPoint}/docker"
  );

  # Fixed allowlisted wrapper executed inside a detached transient systemd unit
  # (`harbordesk-nixos-job.service`) so `nixos-rebuild switch` survives restarts
  # of both `harbordesk` and `harbordesk-syshelper`.
  nixosActionScript = pkgs.writeShellApplication {
    name = "harbordesk-nixos-action";
    runtimeInputs = with pkgs; [
      bash
      coreutils
      git
      gnugrep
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
      ADMIN_USER="${adminName}"
      STATE_FILE="$STATE_DIR/nixos-job.json"
      LOG_FILE="$STATE_DIR/nixos-job.log"
      STARTED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
      RESULT_PATH=""
      DIFF_SUMMARY=""
      TARGET_GEN=0
      CURRENT_STAGE="init"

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
          + (if $targetGen > 0 then {targetGen: $targetGen} else {} end)
          + (if $exitCode != "" then {exitCode: ($exitCode | tonumber)} else {} end)' > "$tmp"
        chmod 0640 "$tmp"
        mv "$tmp" "$STATE_FILE"
      }

      should_emit_alert() {
        case "$MODE" in
          update|update_switch|pull_switch|switch|set_channel|set_channel_build|rollback|switch-gen)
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
        if ! mountpoint -q -- "$STORAGE_MP"; then
          return 0
        fi
        if [ ! -d "$STORAGE_MP/appdata/harbordesk" ]; then
          return 0
        fi
        local queue_dir="$STORAGE_MP/appdata/harbordesk/runtime/alert-queue"
        if [ ! -d "$queue_dir" ]; then
          install -d -m 0770 -o "$ADMIN_USER" -g "$ADMIN_USER" -- "$queue_dir" || return 0
        fi
        local at id tmp dest
        at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        id="nixos-$(date -u +%Y%m%dT%H%M%SZ)-$$"
        tmp="$queue_dir/.$id.json.tmp"
        dest="$queue_dir/$id.json"
        jq -n \
          --arg event "nixosUpgrade" \
          --arg severity "$severity" \
          --arg title "$title" \
          --arg body "$body" \
          --arg at "$at" \
          '{event: $event, severity: $severity, title: $title, body: $body, at: $at}' > "$tmp" || return 0
        chmod 0640 "$tmp" || true
        chown "$ADMIN_USER:$ADMIN_USER" "$tmp" 2>/dev/null || true
        mv "$tmp" "$dest" || rm -f "$tmp"
      }

      fail() {
        local code="''${1:-1}" msg="''${2:-操作失败}"
        echo "[ERROR] $msg"
        write_state "error" "$CURRENT_STAGE" "$msg" "$code" "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        emit_alert "critical" "NixOS $MODE failed ($CURRENT_STAGE)" "$msg"
        exit "$code"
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

      run_flake_update() {
        CURRENT_STAGE="update"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== nix flake update ($FLAKE_ROOT/nixos) ==="
        local lock_file="$FLAKE_ROOT/nixos/flake.lock"
        local lock_bak=""
        local lock_owner=""
        local lock_mode=""
        local before_hash=""
        local after_hash=""
        if [ -f "$lock_file" ]; then
          lock_owner="$(stat -c '%u:%g' "$lock_file" 2>/dev/null || true)"
          lock_mode="$(stat -c '%a' "$lock_file" 2>/dev/null || true)"
          before_hash="$(sha256sum "$lock_file" | awk '{print $1}')"
          lock_bak="$(mktemp)"
          cp -p "$lock_file" "$lock_bak"
        fi
        if ! nix --extra-experimental-features 'nix-command flakes' flake update --flake "path:$FLAKE_ROOT/nixos"; then
          if [ -n "$lock_bak" ] && [ -f "$lock_bak" ]; then
            cp -p "$lock_bak" "$lock_file"
            [ -n "$lock_owner" ] && chown "$lock_owner" "$lock_file" 2>/dev/null || true
            [ -n "$lock_mode" ] && chmod "$lock_mode" "$lock_file" 2>/dev/null || true
            rm -f "$lock_bak"
          fi
          fail 1 "nix flake update 失败（已恢复原 flake.lock）"
        fi
        if [ -f "$lock_file" ]; then
          [ -n "$lock_owner" ] && chown "$lock_owner" "$lock_file" 2>/dev/null || true
          [ -n "$lock_mode" ] && chmod "$lock_mode" "$lock_file" 2>/dev/null || true
          after_hash="$(sha256sum "$lock_file" | awk '{print $1}')"
        fi
        [ -n "$lock_bak" ] && rm -f "$lock_bak"
        if [ -n "$before_hash" ] && [ "$before_hash" = "$after_hash" ] && [ -f "$FLAKE_ROOT/nixos/flake.nix" ]; then
          if grep -qE 'inputs\.nixpkgs\.url[[:space:]]*=[[:space:]]*"github:NixOS/nixpkgs/[0-9a-fA-F]{40}"' "$FLAKE_ROOT/nixos/flake.nix"; then
            echo "[NOTE] nixos/flake.nix 已将 nixpkgs 固定到具体 commit SHA，flake.lock 未发生变化；如需升级系统或内核，请先在 Git 中更新 commit SHA。"
          fi
        fi
      }

      run_build() {
        CURRENT_STAGE="build"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== nixos-rebuild build (path:$FLAKE_ROOT/nixos#$FLAKE_ATTR) ==="
        local build_out
        if ! build_out="$(nix --extra-experimental-features 'nix-command flakes' build --no-link --print-out-paths --no-write-lock-file "path:$FLAKE_ROOT/nixos#nixosConfigurations.$FLAKE_ATTR.config.system.build.toplevel")"; then
          fail 1 "NixOS 预构建或测试校验失败"
        fi
        RESULT_PATH="$(printf '%s\n' "$build_out" | tail -n1)"
        echo "Built: $RESULT_PATH"
        CURRENT_STAGE="diff"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== nvd diff /run/current-system $RESULT_PATH ==="
        if nvd diff /run/current-system "$RESULT_PATH" > "$STATE_DIR/nixos-last-diff.txt" 2>&1; then
          cat "$STATE_DIR/nixos-last-diff.txt"
          DIFF_SUMMARY="$(head -n 60 "$STATE_DIR/nixos-last-diff.txt")"
        fi
      }

      run_set_channel() {
        local target_channel="$1"
        local do_switch="$2"
        if ! [[ "$target_channel" =~ ^(nixos-[0-9]{2}\.(05|11)|nixos-unstable)$ ]]; then
          fail 1 "不支持的 NixOS 通道名称: $target_channel"
        fi
        local flake_file="$FLAKE_ROOT/nixos/flake.nix"
        local lock_file="$FLAKE_ROOT/nixos/flake.lock"
        if [ ! -f "$flake_file" ]; then
          fail 1 "未找到 $flake_file"
        fi
        if ! grep -qE 'inputs\.nixpkgs\.url[[:space:]]*=[[:space:]]*"github:NixOS/nixpkgs/[^"]+"' "$flake_file"; then
          fail 1 "未能在 flake.nix 中识别 inputs.nixpkgs.url（仅支持 github:NixOS/nixpkgs/...）"
        fi

        CURRENT_STAGE="update"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== Switching NixOS nixpkgs input to github:NixOS/nixpkgs/$target_channel ==="

        local flake_bak lock_bak flake_owner flake_mode lock_owner lock_mode
        flake_owner="$(stat -c '%u:%g' "$flake_file" 2>/dev/null || true)"
        flake_mode="$(stat -c '%a' "$flake_file" 2>/dev/null || true)"
        flake_bak="$(mktemp)"
        cp -p "$flake_file" "$flake_bak"
        lock_bak=""
        lock_owner=""
        lock_mode=""
        if [ -f "$lock_file" ]; then
          lock_owner="$(stat -c '%u:%g' "$lock_file" 2>/dev/null || true)"
          lock_mode="$(stat -c '%a' "$lock_file" 2>/dev/null || true)"
          lock_bak="$(mktemp)"
          cp -p "$lock_file" "$lock_bak"
        fi

        restore_flake_files() {
          cp -p "$flake_bak" "$flake_file"
          [ -n "$flake_owner" ] && chown "$flake_owner" "$flake_file" 2>/dev/null || true
          [ -n "$flake_mode" ] && chmod "$flake_mode" "$flake_file" 2>/dev/null || true
          if [ -n "$lock_bak" ] && [ -f "$lock_bak" ]; then
            cp -p "$lock_bak" "$lock_file"
            [ -n "$lock_owner" ] && chown "$lock_owner" "$lock_file" 2>/dev/null || true
            [ -n "$lock_mode" ] && chmod "$lock_mode" "$lock_file" 2>/dev/null || true
          fi
          rm -f "$flake_bak" "$lock_bak"
        }

        sed -i -E "s|(inputs\.nixpkgs\.url[[:space:]]*=[[:space:]]*\")github:NixOS/nixpkgs/[^\"]+(\")|\1github:NixOS/nixpkgs/''${target_channel}\2|" "$flake_file"
        [ -n "$flake_owner" ] && chown "$flake_owner" "$flake_file" 2>/dev/null || true
        [ -n "$flake_mode" ] && chmod "$flake_mode" "$flake_file" 2>/dev/null || true

        if ! nix --extra-experimental-features 'nix-command flakes' flake update --flake "path:$FLAKE_ROOT/nixos"; then
          restore_flake_files
          fail 1 "更新通道 $target_channel 失败（已恢复原 flake.nix 和 flake.lock）"
        fi
        if [ -f "$lock_file" ]; then
          [ -n "$lock_owner" ] && chown "$lock_owner" "$lock_file" 2>/dev/null || true
          [ -n "$lock_mode" ] && chmod "$lock_mode" "$lock_file" 2>/dev/null || true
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

        CURRENT_STAGE="diff"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== nvd diff /run/current-system $RESULT_PATH ==="
        if nvd diff /run/current-system "$RESULT_PATH" > "$STATE_DIR/nixos-last-diff.txt" 2>&1; then
          cat "$STATE_DIR/nixos-last-diff.txt"
          DIFF_SUMMARY="$(head -n 60 "$STATE_DIR/nixos-last-diff.txt")"
        fi

        if [ "$do_switch" = "1" ]; then
          CURRENT_STAGE="switch"
          write_state "running" "$CURRENT_STAGE" "" "" ""
          echo "=== nixos-rebuild switch for channel $target_channel ==="
          if ! nixos-rebuild switch --no-write-lock-file --flake "path:$FLAKE_ROOT/nixos#$FLAKE_ATTR"; then
            restore_flake_files
            fail 1 "切换至通道 $target_channel 失败（已恢复原 flake.nix 和 flake.lock）"
          fi
          RESULT_PATH="$(readlink -f /run/current-system)"
        else
          # Preview-only build succeeded; restore original flake files so workspace stays clean.
          restore_flake_files
          echo "[NOTE] 仅预构建预览完成；原 flake.nix 和 flake.lock 已保持不变。确认无误后可执行切换。"
          return 0
        fi
        rm -f "$flake_bak" "$lock_bak"
      }

      run_switch() {
        CURRENT_STAGE="switch"
        write_state "running" "$CURRENT_STAGE" "" "" ""
        echo "=== nixos-rebuild switch (path:$FLAKE_ROOT/nixos#$FLAKE_ATTR) ==="
        if ! nixos-rebuild switch --no-write-lock-file --flake "path:$FLAKE_ROOT/nixos#$FLAKE_ATTR"; then
          fail 1 "nixos-rebuild switch 失败"
        fi
        RESULT_PATH="$(readlink -f /run/current-system)"
      }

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
          run_flake_update
          run_build
          run_switch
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
          echo "=== switch to generation #$TARGET_GEN ==="
          if ! nix-env -p /nix/var/nix/profiles/system --switch-generation "$TARGET_GEN"; then
            fail 1 "切换 profile 至世代 #$TARGET_GEN 失败"
          fi
          if ! /nix/var/nix/profiles/system/bin/switch-to-configuration switch; then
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
    wantedBy = [ "multi-user.target" "homelab-storage-ready.service" ];
    requires = [ "homelab-storage-ready.service" ];
    after = [ "local-fs.target" "NetworkManager.service" "homelab-storage-ready.service" ];
    bindsTo = [ "homelab-storage-ready.service" ];

    path = with pkgs; [
      config.services.samba.package
      networkmanager
      smartmontools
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
      HARBORDESK_ALLOWED_UIDS = "0,${toString homestead.admin.uid}";
    };

    serviceConfig = {
      Type = "simple";
      User = "root";
      Group = "root";
      RuntimeDirectory = "harbordesk-syshelper";
      RuntimeDirectoryMode = "0750";
      ExecStart = lib.escapeShellArgs [
        "${harbordeskPkg}/bin/harbordesk-syshelper"
        "-socket" socketPath
        "-group" adminName
        "-state-dir" stateDir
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
      ReadWritePaths = [
        stateDir
        storageMount
        "-/srv/pools"
        "-/mnt"
        "-/etc/NetworkManager/system-connections"
        "-/var/lib/samba"
        "-/run/samba"
        "/run/harbordesk-syshelper"
      ];
    };
  };

  # Re-mount managed UUID ext4/xfs data disks recorded in storage.json (nofail).
  systemd.services.harbordesk-storage-mount = {
    description = "Mount HarborDesk managed UUID data disks";
    wantedBy = [ "multi-user.target" "homelab-storage-ready.service" ];
    requires = [ "homelab-storage-ready.service" ];
    after = [ "local-fs.target" "systemd-udev-settle.service" "homelab-storage-ready.service" ];
    before = [ "samba-smbd.service" "docker.service" "harbordesk.service" ];
    bindsTo = [ "homelab-storage-ready.service" ];

    path = with pkgs; [
      util-linux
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
      ExecStart = lib.escapeShellArgs [
        "${harbordeskPkg}/bin/harbordesk-syshelper"
        "-state-dir" stateDir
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
