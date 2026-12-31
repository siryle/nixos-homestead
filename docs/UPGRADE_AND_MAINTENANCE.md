# 升级、回滚与维护

本文档覆盖实机（以 `10.10.10.10` / `homeserver-prod` 为例）的日常升级、NixOS 系统升级、HarborDesk 源码升级、回滚、GC 清理、电源控制及离线装机后接入 Git 的完整流程。

## 1. 生产环境现状

- **配置仓库**：`/etc/nixos/nixos-homestead`（远端 `https://gitea.331213.xyz:7999/sean/nixos-homestead.git`，`main` 分支）
- **配置拆分**：
  - `nixos/hosts/homeserver-prod/`：实机配置直接纳入 Git，设置 `harbordesk.flakeAttr = "homeserver-prod"`，**无需 `skip-worktree`**。
  - `nixos/hosts/homeserver/`：通用模板，供离线 ISO 使用。
- **执行机制**：UI 发起的升级、回滚与 GC 均由 `harbordesk-syshelper` 通过 `systemd-run --unit=harbordesk-nixos-job --collect` 调起独立瞬态单元运行，状态与日志保存在 `/srv/storage/system/harbordesk/syshelper/nixos-job.{json,log}`，切换期间重启 `harbordesk` 不会中断任务。
- **通道与锁文件**：`nixos/flake.nix` 跟踪 `nixos-26.11` 分支并由 `nixos/flake.lock` 锁定提交。通道切换预构建（`set_channel_build`）在临时副本中执行；正式切换（`set_channel`）只更新 `nixpkgs` 输入，成功后保留工作区改动待你确认提交。

---

## 2. 日常升级的三种方式

### 方式一：HarborDesk Web UI（推荐）

1. 登录 `http://10.10.10.10`，进入 **控制面板 → 更新与备份 → 工作台备份与灾难恢复**。
2. 确认顶部显示 **Git 工作区干净**、**nvd 已就绪**、根分区可用空间充足（建议 ≥ 10 GB）。
3. 选择操作：
   - **稳妥模式**：先点 **「拉取并预构建」**（执行 `git pull --ff-only` + `nix build` + 测试 + `nvd diff`，不切换系统），确认无误后再点 **「拉取更新并切换」**。
   - **一步到位**：直接点 **「拉取更新并切换」**，输入 `SWITCH` 确认。
4. 观察 4 步流水线（拉取 → 预构建校验 → `nvd` 对比 → 切换生效）完成，刷新可见新世代号。

### 方式二：一键发布脚本（严禁实机编译）

提供 [deploy-from-vm.ps1](../scripts/deploy-from-vm.ps1)（Windows PowerShell 5.1）与 [deploy-from-vm.sh](../scripts/deploy-from-vm.sh)（Linux / macOS / WSL）。脚本按 **VMware（默认 `192.168.80.129`）→ 本地 `nix` → WSL `nix`** 顺序选择构建机，全部不可用时直接报错，**绝不在 `10.10.10.10` 上编译**。

```powershell
# 预览执行计划（不修改任何机器）
.\scripts\deploy-from-vm.ps1 -DryRun

# 构建并差量部署至 10.10.10.10（推荐配合 -AutoRollback，切换或健康检查失败时自动回滚系统世代与 Git HEAD）
.\scripts\deploy-from-vm.ps1 -AutoRollback
.\scripts\deploy-from-vm.ps1 -AutoRollback -SudoPasswordFile D:\secrets\prod-sudo.txt

# 仅构建离线 ISO、校验 SHA-256 并导出（不部署生产机）
.\scripts\deploy-from-vm.ps1 -BuildIso -SkipProd
```

```bash
./scripts/deploy-from-vm.sh --dry-run
./scripts/deploy-from-vm.sh --auto-rollback
./scripts/deploy-from-vm.sh --build-iso --skip-prod --export-iso-dir "$PWD"
```

在 Linux 测试虚拟机上，可用已构建的二进制文件验证发布。以下命令需要 Node.js 22 或以上版本。测试使用临时数据库、临时挂载目录和随机回环端口，退出后清理。覆盖发布检查、登录、分片续传、下载、ZIP、取消及任务记录。

```bash
pkg=$(nix build --no-link --print-out-paths ./nixos#harbordesk)
bash scripts/test-harbordesk-vm.sh "$pkg/bin/harbordesk"
bash scripts/test-apply-release.sh
```

Windows 与 Shell 客户端共用 `scripts/apply-release.sh`。生产端会在持锁后读取原系统路径，核对 Git 包对应的提交并检查激活结果。若发现后续发布已经更改系统或仓库，自动回滚会停止，避免覆盖新版本。导出 ISO 时，同目录生成的 `.iso.release` 文件记录提交、HarborDesk 版本与镜像 SHA-256。

> **共享部署锁**：`deploy-from-vm.*` 与 Web UI 发起的 `harbordesk-nixos-action` 共享 `/run/lock/homestead-deploy.lock`，防止并发修改 `flake.{nix,lock}`、系统 profile 或执行 GC。

> **旧数据库迁移保护**：若检测到 `/srv/storage/appdata/harbordesk/harbordesk.db` 存在而 `/srv/storage/system/harbordesk/harbordesk.db` 不存在，脚本会自动中止切换并打印迁移命令，防止以空库启动。迁移步骤：
> ```bash
> sudo systemctl stop harbordesk harbordesk-syshelper
> sudo install -d -m 0755 -o root -g root /srv/storage/system
> sudo mv /srv/storage/appdata/harbordesk /srv/storage/system/harbordesk
> ```

### 方式三：SSH 命令行

```bash
sudo git -c safe.directory=/etc/nixos/nixos-homestead -C /etc/nixos/nixos-homestead pull --ff-only
sudo nixos-rebuild switch --no-write-lock-file --flake path:/etc/nixos/nixos-homestead/nixos#homeserver-prod
```

### 升级后核实

```bash
systemctl is-system-running
systemctl is-active homelab-storage-ready homelab-data-ssd-ready docker samba-smbd \
  harbordesk-syshelper harbordesk-storage-mount harbordesk \
  homelab-docker-host-fw homelab-docker-published-fw homelab-net-fallback
sudo /run/current-system/sw/bin/harbordesk-check-release
sudo iptables -S homelab-docker-trusted | head -n 10
```

---

## 3. 升级 NixOS 系统与内核

- **小版本 / 安全更新**：在 HarborDesk UI 点 **「更新 `flake.lock` 并切换」**，或在开发机执行 `nix flake update nixpkgs --flake path:./nixos` 后走预验证流程。
- **跨大版本升级**（如 `26.11 → 27.05`）：
  1. 修改 `nixos/flake.nix` 中的 `nixpkgs` 分支，**不要修改** `system.stateVersion = "26.11"`。
  2. 执行 `nix --extra-experimental-features 'nix-command flakes' flake update nixpkgs --flake path:./nixos`。
  3. 检查 [nixos/packages/harbordesk/default.nix](../nixos/packages/harbordesk/default.nix) 中的条件 Go `1.27.5` 源码覆盖（`lib.versionOlder go.version "1.27.5"`）：新 `nixpkgs` 自带 Go `>= 1.27.5` 时会自动跳过覆盖。
  4. 同步代码至 VMware 验证机（`192.168.80.129`，保留 VM 专属硬件与设置文件），验证构建、单测和 `lecoo-ec-hwmon.c` 内核模块编译：
     ```bash
     nix --extra-experimental-features 'nix-command flakes' flake check --no-write-lock-file path:./nixos
     nix --extra-experimental-features 'nix-command flakes' build --no-link path:./nixos#nixosConfigurations.homeserver.config.system.build.toplevel
     ```
  5. 推送至 `origin/main` 后，在 `10.10.10.10` 先点「拉取并预构建」核对 `nvd` 差异，再切换并按需重启。

---

## 4. 升级 HarborDesk 应用

1. 直接在 `nixos/packages/harbordesk/src/` 内修改代码（详见 [SOURCE.md](../nixos/packages/harbordesk/SOURCE.md)）。不要提交 `internal/webui/dist/`。
2. 仅在改动依赖时同步更新 `default.nix` 的 `vendorHash` 或 `npmDepsHash`（`.gitattributes` 已固定 `package-lock.json`、`go.mod`、`go.sum` 为 `eol=lf`）。
3. 启用 `.githooks/pre-commit` 后，提交时会自动递增版本号；推送后按第 2 节升级。

> 单独升级 Docker 应用容器不走 `nixos-rebuild`，直接在 HarborDesk **容器与栈**（含镜像仓库、镜像维护、栈备份）中拉取新镜像即可。

---

## 5. 回滚、差异对比、GC 与电源

| 操作 | HarborDesk UI | SSH 等价命令 |
| --- | --- | --- |
| 对比差异 | 世代列表点「对比差异」 | `nvd diff /nix/var/nix/profiles/system-<旧世代>-link /run/current-system` |
| 回滚世代 | 目标行点「回滚至此世代」（输入 `ROLLBACK`） | `sudo nixos-rebuild switch --rollback` |
| 清理旧世代 | 点「清理旧世代 (GC)」（保留 `1–365` 天，输入 `GC`） | `sudo nix-collect-garbage --delete-older-than 30d && sudo /run/current-system/bin/switch-to-configuration boot` |
| 重启 / 关机 | 右上角「电源与重启」（延迟 5 秒可取消，输入 `REBOOT` / `POWEROFF`） | `sudo reboot` / `sudo poweroff` |

- **回滚边界**：只恢复系统与软件包，不会回滚 SQLite 数据库或业务容器数据。
- **并发安全锁**：升级、回滚或 GC 运行期间，后端会阻止重启与关机请求。
- **无法启动时**：在 `systemd-boot` 菜单中选择上一个可用世代。

---

## 6. 离线 ISO 装机后接入 Git 与排障

### 接入 Git 开启 UI `git pull`

离线 ISO 打包的是无 `.git` 的源码快照。新装机联网后，建议为新主机建立独立目录 `nixos/hosts/<hostname>/` 并设置 `harbordesk.flakeAttr = "<hostname>"`，不要对模板 `homeserver/settings.nix` 设 `skip-worktree`：

```bash
sudo bash -c '
set -euo pipefail
HOST_ATTR="myserver"
git clone https://gitea.331213.xyz:7999/sean/nixos-homestead.git /tmp/nixos-homestead-git
mkdir -p "/tmp/nixos-homestead-git/nixos/hosts/${HOST_ATTR}"
cp /etc/nixos/nixos-homestead/nixos/hosts/homeserver/hardware-configuration.nix "/tmp/nixos-homestead-git/nixos/hosts/${HOST_ATTR}/"
cp /etc/nixos/nixos-homestead/nixos/hosts/homeserver/settings.nix "/tmp/nixos-homestead-git/nixos/hosts/${HOST_ATTR}/"
# 参考 nixos/hosts/homeserver-prod/default.nix 创建 default.nix，并在 settings.nix 中设置 harbordesk.flakeAttr = "'"${HOST_ATTR}"'";
mv /etc/nixos/nixos-homestead "/etc/nixos/nixos-homestead-backup-$(date +%Y%m%d-%H%M%S)"
mv /tmp/nixos-homestead-git /etc/nixos/nixos-homestead
chown -R root:root /etc/nixos/nixos-homestead
'
```

### 常用排障命令

```bash
# 检查生产机是否存在误改的受跟踪文件
sudo git -c safe.directory=/etc/nixos/nixos-homestead -C /etc/nixos/nixos-homestead status -uno
sudo git -c safe.directory=/etc/nixos/nixos-homestead -C /etc/nixos/nixos-homestead diff

# 查看 HarborDesk 升级任务原始日志（旧目录迁移前位于 appdata/harbordesk/syshelper/）
sudo tail -n 100 /srv/storage/system/harbordesk/syshelper/nixos-job.log
sudo cat /srv/storage/system/harbordesk/syshelper/nixos-job.json
```

---

## 7. 实机里程碑

| 日期 | 提交 / 世代 | 关键变化 |
| --- | --- | --- |
| 2026-12-30 | `9aa64ce` / `system-88-link` | 新增懒加载客户端 `.docx` / `.xlsx` / `.pptx` 预览（`docx-preview`、`jszip`、`pptxtojson`；上限 32 MiB，旧版 `.doc`/`.xls`/`.ppt` 除外），HarborDesk `v1.5.1`（离线 ISO 仍为 `v1.3.6` / `da7b4a7`） |
| 2026-12-30 | `c4d77fc` | 修复 `v1.4.9` 全栈审计问题（Range 续传计数、收集上传空间守卫、`rows.Err()` 与备份 WaitGroup 生命周期、按序列号采集磁盘健康、NixOS 模块/CI/pre-commit 加固并补充 `track2AuditV149` 测试） |
| 2026-12-29 | `a87beda` / `system-86-link` | 修复图表 `ResizeObserver` 回调 ref 绑定并合并 `NetworkView` 为 3 页签（接口与流量、路由与诊断、容器网络），HarborDesk `v1.4.9`（离线 ISO 仍为 `v1.3.6` / `da7b4a7`） |
| 2026-12-29 | `63f4ee9` | 图表坐标轴外置并裁剪前导空值；移除 `https-proxy.nix` 与内置 DDNS，`InfraStatusCard` 精简为 3 卡片（数据备份、UPS 保护、SnapRAID） |
| 2026-12-29 | `34cfd3a` | 新增 SQLite `system_metrics_history` 网络 Rx/Tx 与磁盘 I/O 历史采集与迁移，`ResourceView`（5 页签）与图表全面升级 |
| 2026-12-29 | `46cfece` / `system-81-link` | UI 架构收敛：存储挂载迁入「文件空间 → 存储挂载」、工作台备份与灾难恢复常驻「控制面板 → 更新与备份」，HarborDesk `v1.4.3`（离线 ISO 仍为 `v1.3.6` / `da7b4a7`） |
| 2026-12-29 | `6d7a540` / HarborDesk `v1.4.2` | 拆分独立桌面应用「数据备份」（含用户数据备份）与「UPS 保护」，镜像仓库/维护/栈备份整合至「容器与栈」，修复 v1.4.1 审计项 |
| 2026-12-29 | `6e1ed87` / `system-79-link` | `/var/lib/harbordesk-alerts` 共享告警队列、管理员 TOTP 重置 UI、Restic 快照浏览/校验、`options.nix` 优先级修复，HarborDesk `v1.4.1` |
| 2026-12-29 | `64dea9d` / `system-78-link` | 第二轮审计修复（备份锁/回滚、WebDAV 应用密码、TOTP 恢复与速率限制），HarborDesk `v1.4.0` |
| 2026-12-29 | `89dee1a` / `system-77-link` | SnapRAID / Caddy HTTPS+DDNS 按需模块（注：`https-proxy.nix` 与内置 DDNS 已于 `63f4ee9` 移除）、任务中心异步备份、TOTP 2FA，HarborDesk `v1.3.9` |
| 2026-12-29 | `6af63f5` / `system-76-link` | 上线 Restic/Rclone/USB 用户数据备份、NUT UPS 断电保护（`ups.nix`），落地全量审计修复，HarborDesk `v1.3.8` |
| 2026-12-29 | `53eee49` / `system-75-link` | 适配企业微信自建应用通知、合并 SMART 自检至健康与休眠页、精简硬件卡片排版，HarborDesk `v1.3.7` |
| 2026-12-29 | `cd4929c` / `system-74-link` | 新增 `docker.allowBridgeHostAccess = true`（`homelab-docker-trusted`），放行所有 Docker 桥接容器访问 HarborDesk、Samba（`445`）与宿主机网络端口 |
| 2026-12-28 | `da7b4a7` / `system-72-link` | 修复 12 项审计问题（安装器 `diskseq` 复核、同名上传冲突、备份完整性与回滚、管理端口防火墙联动、旧脚本迁移、macvlan 路由自愈等），HarborDesk `v1.3.6`，重打离线 ISO |
| 2026-12-28 | `da824b6` / `system-71-link` | `homeserver-prod` 开启 `allowRootPasswordLogin = true`，`harbordesk.service` 允许内置 Web 终端执行 `sudo`/`su` |
| 2026-12-26 | `fff3ae2` / `Gen #37` | 拆分独立生产配置 `nixos/hosts/homeserver-prod/`，移除 `skip-worktree` |
| 2026-12-26 | `712c72b` → `5a4a5b8` | 切换源码构建 HarborDesk、上线 UI 系统更新与电源控制、将生产机 `/etc/nixos/nixos-homestead` 纳入 Git 并固定依赖锁文件为 `eol=lf` |
