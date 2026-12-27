# NixOS 实机升级与维护手册

本文档说明 `nixos-homestead`（以实机 `10.10.10.10` 为例）的日常升级、NixOS 系统/软件包升级、HarborDesk 升级、回滚、旧世代清理（GC）及离线 ISO 装机后的 Git 接入步骤。

---

## 1. 当前实机部署现状

- **配置仓库路径**：`/etc/nixos/nixos-homestead`（Git 仓库，远端 `https://gitea.331213.xyz:7999/sean/nixos-homestead.git`，跟踪 `main` 分支）
- **实机配置管理（`homeserver-prod`）**：
  - `nixos/hosts/homeserver-prod/settings.nix` 与 `nixos/hosts/homeserver-prod/hardware-configuration.nix` 直接纳入 Git 版本控制，无本地覆盖冲突，**无需 `skip-worktree`**。
  - `nixos/hosts/homeserver/` 保留为通用模板，继续供离线 ISO 安装器使用。
  - `harbordesk.flakeAttr = "homeserver-prod"` 让 HarborDesk UI 与 `harbordesk-syshelper` 自动针对 `#homeserver-prod` 执行构建与切换。
- **HarborDesk Web 管理入口**：`http://10.10.10.10` → **控制面板 → 系统更新与电源**
- **底层执行机制**：所有升级、回滚、GC 均由 `harbordesk-syshelper` 通过 `systemd-run --unit=harbordesk-nixos-job --collect` 调起独立瞬态单元执行白名单包装脚本 `harbordesk-nixos-action`，任务状态与日志持久化在 `/srv/storage/appdata/harbordesk/syshelper/nixos-job.{json,log}`，切换期间重启 `harbordesk` 与 `harbordesk-syshelper` 不会中断任务。
- **关键前提提醒**：[nixos/flake.nix](../nixos/flake.nix) 当前锁定了具体的 `nixpkgs` commit SHA（`1fbe61b5b2...`），而不是滚动分支 `nixos-26.11`。因此直接在 UI 点「更新 `flake.lock` 并切换」**不会**拉取更新的 `nixpkgs` 提交。

---

## 2. 场景 A：日常配置 / HarborDesk 代码升级（最常用）

### 方式一：通过 HarborDesk UI（推荐）

1. 登录 `http://10.10.10.10`，进入 **控制面板 → 系统更新与电源**。
2. 确认顶部状态：
   - **Git 工作区干净**
   - **nvd 已就绪**
   - **根分区可用**空间充足（建议 ≥ 10 GB）
3. 选择操作：
   - 稳妥模式：先点 **「拉取并预构建」**（执行 `git pull --ff-only` + `nix build` + `npm test` + Go `doCheck` + `nvd diff`，不切换系统）；查看日志和差异无误后再点 **「拉取更新并切换」**。
   - 一步到位：直接点 **「拉取更新并切换」**，在确认弹窗输入 `SWITCH` 并确认。
4. 观察 4 步流水线（`1. 拉取更新 → 2. 预构建校验 → 3. nvd 对比 → 4. 切换生效`）和实时终端日志。切换期间页面可能短暂重连，刷新后可见新世代号与 `任务状态：已完成 (pull_switch)`。

### 方式二：通过 SSH 命令行

```bash
sudo git -c safe.directory=/etc/nixos/nixos-homestead -C /etc/nixos/nixos-homestead pull --ff-only
sudo nixos-rebuild switch --no-write-lock-file --flake path:/etc/nixos/nixos-homestead/nixos#homeserver-prod
```

### 升级后核实

```bash
# 查看系统与全部服务状态
systemctl is-system-running
systemctl is-active homelab-storage-ready homelab-data-ssd-ready docker samba-smbd \
  harbordesk-syshelper harbordesk-storage-mount harbordesk \
  homelab-docker-host-fw homelab-docker-published-fw homelab-net-fallback

# HarborDesk 健康检查
curl -fsS http://127.0.0.1:80/healthz
curl -fsS http://127.0.0.1:80/api/harbordesk/status
```

---

## 3. 场景 B：升级 NixOS 系统内核与全部软件包

由于 `nixos/flake.nix` 当前固定了 `nixpkgs` commit SHA，系统级升级需先在开发机更新锁文件并经 VMware 虚拟机验证。

### 步骤 1：在开发机更新 `nixpkgs`

- **同大版本更新（例如 `26.11` 补丁/内核小版本）**：
  - 将 `nixos/flake.nix` 中的 `inputs.nixpkgs.url` 更新为新的 `nixpkgs` commit SHA，或改为滚动分支 `github:NixOS/nixpkgs/nixos-26.11`。
- **跨大版本升级（例如 `26.11 → 27.05`）**：
  - 修改 `inputs.nixpkgs.url` 为目标稳定分支（如 `github:NixOS/nixpkgs/nixos-27.05`）。
  - **不要修改** `nixos/hosts/homeserver/default.nix` 中的 `system.stateVersion = "26.11"`（保持初始安装版本）。
- 更新锁文件：
  ```bash
  nix --extra-experimental-features 'nix-command flakes' flake update --flake path:./nixos
  ```

### 步骤 2：检查兼容性

- 检查 [nixos/packages/harbordesk/default.nix](../nixos/packages/harbordesk/default.nix) 中的 Go `1.27.5` 源码覆盖补丁（`compiler = go.overrideAttrs ...`）：
  - 如果新 `nixpkgs` 自带的 Go 已 `>= 1.27.5`，可移除该临时覆盖以节省自编译 Go 工具链时间。
  - 如果仍需覆盖，确认 `go.overrideAttrs` 补丁仍可正常应用。
- 如改为滚动分支 `nixos-26.11`，之后就可以直接在 HarborDesk UI 点击 **「更新 `flake.lock` 并切换」** 触发小版本升级。

### 步骤 3：在 VMware Linux 虚拟机预验证

1. 同步代码至 VMware 验证机（`192.168.80.128`），保留 VM 专属的 `hardware-configuration.nix`、`vm-validation.nix`、`settings.nix`。
2. 执行构建与检查：
   ```bash
   nix --extra-experimental-features 'nix-command flakes' flake check --no-write-lock-file path:./nixos
   nix --extra-experimental-features 'nix-command flakes' build --no-link path:./nixos#nixosConfigurations.homeserver.config.system.build.toplevel
   ```
   重点确认：
   - `harbordesk-web` 构建与 `npm test` 通过
   - `harbordesk` 构建与 Go `doCheck` 离线单测通过
   - `lecoo-ec-hwmon.c` 内核模块在目标新内核上成功编出 `.ko`
3. 必要时执行 `nixos-rebuild switch` 并复测主盘 `/srv/storage` 卸载/重挂联动。

### 步骤 4：推送并应用到实机 `10.10.10.10`

1. 提交 `nixos/flake.nix`、`nixos/flake.lock`（及必要的 `default.nix` 调整）并推送到 `origin/main`。
2. 在 `10.10.10.10` 的 HarborDesk UI 点击 **「拉取并预构建」**，检查 `nvd` 差异（特别是内核、systemd、Docker、Samba 版本变化）。
3. 确认无误后点击 **「拉取更新并切换」**（输入 `SWITCH`）。
   - 若涉及内核或跨大版本变更，建议切换后安排一次重启（UI「重启服务器」输入 `REBOOT`，5 秒倒计时内可取消）。

---

## 4. 场景 C：升级 HarborDesk 应用本身

1. 更新 `nixos/packages/harbordesk/src/` 内的源码（不要提交 `internal/webui/dist/` 和 `docs/validation/`，参见 [SOURCE.md](../nixos/packages/harbordesk/SOURCE.md)）。
2. 如改动了依赖：
   - `go.mod` / `go.sum` 变更 → 同步更新 `nixos/packages/harbordesk/default.nix` 的 `vendorHash`
   - `web/package.json` / `web/package-lock.json` 变更 → 在 LF 行尾下更新 `npmDepsHash`（`.gitattributes` 已固定 `package-lock.json`、`go.mod`、`go.sum` 为 `eol=lf`）
3. 提交推送到 `origin/main`。
4. 在 `10.10.10.10` 的 HarborDesk UI 点 **「拉取更新并切换」**（输入 `SWITCH`）。

> 单独升级 Docker 容器应用时，不走 `nixos-rebuild`，继续通过 HarborDesk「容器与栈」或 Compose 独立拉取新镜像即可。

---

## 5. 回滚、差异对比与清理旧世代（GC）

### 查看世代与 `nvd` 对比

- 在 HarborDesk UI **控制面板 → 系统更新与电源 → 系统世代与一键回滚** 中，点击任意历史世代右侧的 **「对比差异」**，可查看与当前运行世代之间的软件包增删/版本差异。
- 命令行等价操作：
  ```bash
  nixos-rebuild list-generations
  nvd diff /nix/var/nix/profiles/system-<旧世代>-link /run/current-system
  ```

### 回滚

- **UI 回滚**：在目标历史世代行点击 **「回滚至此世代」**，输入 `ROLLBACK` 确认。
- **SSH 回滚上一世代**：
  ```bash
  sudo nixos-rebuild switch --rollback
  ```
- **无法进入系统时**：重启并在 `systemd-boot` 启动菜单选择上一个可用世代启动。
- **重要提示**：回滚**只恢复操作系统与软件包**，不会回滚 HarborDesk SQLite 数据库或业务容器数据。

### 清理旧世代（GC）

- **UI 清理**：点击 **「清理旧世代 (GC)」**，设置保留天数（`1–365`，推荐 `30`），输入 `GC` 确认。清理完成后会自动刷新 `systemd-boot` 启动菜单，且**不会删除当前运行世代**。
- **SSH 等价命令**：
  ```bash
  sudo nix-collect-garbage --delete-older-than 30d
  sudo /run/current-system/bin/switch-to-configuration boot
  ```

---

## 6. 电源操作与并发锁定

- HarborDesk **系统更新与电源** 提供延迟 5 秒、倒计时内可随时取消的 **重启服务器**（需输入 `REBOOT`）与 **关闭服务器**（需输入 `POWEROFF`）。
- 仅重启 HarborDesk 进程且不中断 Docker 容器时，使用 **「重启工作台」**。
- **安全锁**：只要有升级、回滚或 GC 任务正在执行，后端会强制拦截重启和关机请求，直到任务结束。

---

## 7. 常见问题与离线 ISO 装机接入 Git

### Q1：用离线 ISO 新装的机器能直接点 `git pull` 吗？

离线 ISO（`nixos/installer/iso.nix`）打包的是不含 `.git` 的源码快照，不联网装机。新装机完成后，UI 的「仅 git pull / 拉取并预构建 / 拉取更新并切换」会置灰，但本地预构建、回滚、`nvd` 对比、GC 和电源控制全部正常。

联网后如需开启 UI `git pull`，可执行一次转换（先确认仓库地址可达）：

```bash
sudo bash -c '
set -euo pipefail
git clone https://gitea.331213.xyz:7999/sean/nixos-homestead.git /tmp/nixos-homestead-git
cp /etc/nixos/nixos-homestead/nixos/hosts/homeserver/hardware-configuration.nix /tmp/nixos-homestead-git/nixos/hosts/homeserver/
cp /etc/nixos/nixos-homestead/nixos/hosts/homeserver/settings.nix /tmp/nixos-homestead-git/nixos/hosts/homeserver/
git -C /tmp/nixos-homestead-git update-index --skip-worktree nixos/hosts/homeserver/settings.nix
mv /etc/nixos/nixos-homestead "/etc/nixos/nixos-homestead-backup-$(date +%Y%m%d-%H%M%S)"
mv /tmp/nixos-homestead-git /etc/nixos/nixos-homestead
chown -R root:root /etc/nixos/nixos-homestead
'
```

### Q2：若其他机器仍沿用模板 `nixos/hosts/homeserver/settings.nix` 并标记 `skip-worktree`

`10.10.10.10` 已迁至独立的 `nixos/hosts/homeserver-prod/`，正常情况下不再遇到此冲突。

> **⚠️ 警告：不推荐使用 `skip-worktree`**
> 对 `nixos/hosts/homeserver/settings.nix` 设置 `skip-worktree` 会导致上游新增或修改字段时 `git pull` 冲突或静默漏配，建议像 `homeserver-prod` 一样为每台主机创建独立目录 `nixos/hosts/<hostname>/` 并设置 `harbordesk.flakeAttr`。

如果其他机器暂时沿用模板并设了 `skip-worktree`，当上游改动模板时可按如下步骤人工合并：

```bash
cd /etc/nixos/nixos-homestead
sudo cp nixos/hosts/homeserver/settings.nix /tmp/settings.nix.host
sudo git update-index --no-skip-worktree nixos/hosts/homeserver/settings.nix
sudo git checkout -- nixos/hosts/homeserver/settings.nix
sudo git pull --ff-only
# 对比模板变更并将需要的新字段合并回 /tmp/settings.nix.host，确认后覆盖回去：
sudo diff -u nixos/hosts/homeserver/settings.nix /tmp/settings.nix.host || true
sudo cp /tmp/settings.nix.host nixos/hosts/homeserver/settings.nix
sudo git update-index --skip-worktree nixos/hosts/homeserver/settings.nix
sudo rm -f /tmp/settings.nix.host
```

### Q3：`git pull` 失败提示工作区有未提交的受跟踪修改

先检查误改文件后再决定还原或保留：

```bash
sudo git -c safe.directory=/etc/nixos/nixos-homestead -C /etc/nixos/nixos-homestead status -uno
sudo git -c safe.directory=/etc/nixos/nixos-homestead -C /etc/nixos/nixos-homestead diff
```

### Q4：查看升级任务原始日志

```bash
sudo tail -n 100 /srv/storage/appdata/harbordesk/syshelper/nixos-job.log
sudo cat /srv/storage/appdata/harbordesk/syshelper/nixos-job.json
```

---

## 8. 实机迁移记录（2026-12-26）

### 10.10.10.10 迁移至 Git 仓库与 `homeserver-prod`

1. **源码构建与全仓审查修复（`712c72b`）**：切换到从 `nixos/packages/harbordesk/src/` 构建 HarborDesk v1.2.0，移除旧预编译二进制；补齐离线 ISO 的 `harbordesk-syshelper.nix` 闭包、`bindsTo` 热插拔联动与 systemd 加固，并开启 Go 离线单测。
2. **UI 系统维护功能上线 & 切换为 Git 仓库（`0865d57`、`9d5c68e`、`5a4a5b8`）**：
   - 上线 HarborDesk「控制面板 → 系统更新与电源」（`git pull` / `flake update`、`nvd` 差异对比、一键回滚、GC 清理、延迟可取消关机/重启）。
   - 将 `10.10.10.10` 的 `/etc/nixos/nixos-homestead` 切换为 Git 仓库（`main` 分支）。
   - 发现并修复跨平台 CRLF/LF 导致的 `npmDepsHash` 不一致问题（`.gitattributes` 固定 `package-lock.json`、`go.mod`、`go.sum` 为 `eol=lf`）。
   - 完成 UI 实机走查与 3 项打磨，并验证 HarborDesk 自身 `pull_switch` 流水线无痛自升级（`Gen #35 → #36`）。
3. **拆分为独立主机配置 `homeserver-prod`（`fff3ae2`、`Gen #37`）**：
   - 将 `10.10.10.10` 的实际 `settings.nix` 与 `hardware-configuration.nix` 纳入 `nixos/hosts/homeserver-prod/` 管理，`harbordesk.flakeAttr = "homeserver-prod"`；保留 `nixos/hosts/homeserver/` 作为离线 ISO 通用模板。
   - 在 `10.10.10.10` 移除 `skip-worktree` 并完成迁移切换，核实 `git status --porcelain` 为空、`harbordesk-syshelper` 指向 `-flake-attr homeserver-prod`、全部 10 个核心服务为 `active`、HarborDesk 健康检查通过。
