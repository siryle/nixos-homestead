# NixOS Homestead

`nixos-homestead` 是独立的 NixOS 家庭服务器项目：系统和服务配置放入 Git，应用数据保留在独立数据盘。
本地项目目录为 `D:\Gitea\nixos-homestead`。

目标硬件为 **x86_64、16GB 内存、UEFI**。实机 `10.10.10.10` 已部署并纳入 Git 管理（`nixos/hosts/homeserver-prod/`）。
系统盘与数据盘是不同的物理磁盘；数据盘必须保留。

## 当前方案

- NixOS 原生管理用户、SSH、网络、防火墙和 Samba。
- HarborDesk 支持[挂载已有数据分区与 USB 外接设备](docs/EXTERNAL_STORAGE.md)，可按卷设置只读、读写和自动挂载。
- Docker 运行容器，HarborDesk（Linux 原生主程序，内嵌 FileShelf + StackPier，配合 syshelper）作为自定义 NixOS 项目部署，并通过 StackPier 管理应用 Compose 栈。
- 支持通过定制**离线版**安装 ISO（`nixos/installer/iso.nix`）直接安装：启动后 `tty1` 自动拉起 `homelab-install` 向导（保留 `YES` 清盘确认与交互设密码），内置项目模板、HarborDesk、预构建 `homeserver` 闭包与 `nixpkgs` 源码，支持 `--offline` 优先离线安装。
- 管理员支持在安装期间交互设置 SSH 与 `sudo` 密码（`admin.allowPasswordAuth = true`）。`root` SSH 密码登录默认关闭（`prohibit-password`），仅在显式设置 `admin.allowRootPasswordLogin = true` 时允许。
- 数据盘配置 udev 热插拔（`ACTION=="add"`）与开机自动挂载规则：后续插入 1.8T XFS 原盘时自动挂载到 `/srv/storage` 并拉起 Samba、Docker 与 HarborDesk。
- Samba 按 `samba.shares`（默认 `data`、`media`、`public`）直接共享主盘对应目录，均要求管理员认证、SMB3 和加密，且只依赖主盘；默认启用局域网自动发现（`Avahi` mDNS `<hostName>.local` 与 `samba-wsdd` Windows 网络发现，均通过 `homestead.samba.discovery` 控制且仅在 `trustedInterfaces` 放行 UDP `5353`/`3702` 与 TCP `5357`）以及 `vfs_recycle` 回收站（`homestead.samba.recycle`，默认目录 `.smb_recycle`、保留 `30` 天并每日自动清理）。Docker 和 HarborDesk 依赖所需数据盘挂载与 UUID 校验，缺盘时不向系统盘空目录写入。
- HarborDesk 默认监听 `0.0.0.0:80` 并仅在 `samba.trustedInterfaces`（实际局域网网卡）上放行管理端口；数据与配置默认位于 `/srv/storage/system/harbordesk`（可通过 `harbordesk.dataDir` 自定义，旧路径 `/srv/storage/appdata/harbordesk` 不会自动迁移，启动时若检测到旧库会输出迁移提示），默认挂载整块主数据盘 `storage:/srv/storage:rw`（无需预先存在 `data`/`media`/`public` 子目录；可通过 `harbordesk.defaultMounts` 自定义；FileShelf 索引会自动跳过 `appdata`、`system`、`cache`、`backups`、`lost+found`、`@eaDir`、`$RECYCLE.BIN`、`syshelper` 及 `dataDir`，Samba 亦禁止导出 `system/` 与 HarborDesk 数据目录）。可选 `harbordesk.cookieSecure = true`（HTTPS 场景）、`harbordesk.trustedProxies`（反向代理信任列表）与 `hardware.lecooEcHwmon = true`（仅 Lecoo MINI PRO-AHP 主机构建风扇 RPM 内核模块）。
- v1.1.9 已移除 Linky，原有 `7999` 反代、DDNS 和证书自动续期不再由 HarborDesk 提供；旧配置中的 `enableProxy` / `proxyPort` 不再生效。此前通过该端口发布的站点需使用其独立服务入口。

配置跟踪 NixOS 26.11 稳定分支（`github:NixOS/nixpkgs/nixos-26.11`），精确已验证提交锁定在 `nixos/flake.lock`。
更新 `nixos/flake.lock` 可拉取小版本与安全更新；跨大版本升级时再切换分支。
HarborDesk 源码已纳入 `nixos/packages/harbordesk/src/`（版本见 [VERSION](nixos/packages/harbordesk/src/VERSION)）。Nix 按锁文件构建前端，再编译嵌入前端的主程序和 syshelper，不再依赖外部仓库的预编译二进制。来源和维护方法见 [源码说明](nixos/packages/harbordesk/SOURCE.md)。执行 `git config core.hooksPath .githooks` 后，`.githooks/pre-commit` 会在功能代码变更时自动递增 HarborDesk 版本号。

## NAS 管理与离线恢复

[管理功能与恢复手册](docs/NAS_RECOVERY.md) 说明统一回收站、资源监控、硬盘休眠、容器网络、深度扫描、外链收集和更换系统盘后的恢复流程。

## 从哪里开始

先读 [迁移设计](docs/NIXOS_MIGRATION.md)，安装时再按 [NixOS 安装与运维说明](docs/NIXOS_SETUP.md) 操作。
实机日常升级、系统升级、回滚与 GC 见 [实机升级与维护手册](docs/NIXOS_UPGRADE.md)。
配置已在 VMware 中完成一次端到端验证，详见 [验证记录](docs/VMWARE_VALIDATION.md)。

主要配置位于：

```text
nixos/
  flake.nix
  hosts/homeserver/
    default.nix
    settings.nix               # 通用模板（供离线 ISO 使用）
    hardware-configuration.nix # 在目标机器生成
  hosts/homeserver-prod/       # 实机 10.10.10.10 生产配置（已纳入 Git）
    default.nix
    settings.nix               # 含 harbordesk.flakeAttr = "homeserver-prod"
    hardware-configuration.nix
  modules/
    base.nix
    net-fallback.nix           # 换主板网卡改名时的单线回退（双网卡安全）
    storage.nix
    samba.nix
    containers.nix             # Docker 服务与 network_mode: host 端口自动放行
    harbordesk.nix             # HarborDesk 原生 systemd 服务模块
    harbordesk-syshelper.nix   # 特权助手与 NixOS 升级/回滚/GC/电源包装脚本
  packages/
    harbordesk/
      default.nix              # 从源码构建前端和两个 Go 程序
      SOURCE.md                # 导入来源、构建和更新说明
      src/                     # HarborDesk 后端、前端、测试及锁文件
  installer/
    iso.nix                    # 定制 NixOS 安装 ISO 定义
    homelab-install.sh         # 自动分区、生成配置、安装与密码设置向导
  tests/storage.nix            # 临时虚拟机中的挂载依赖测试
```

当前配置会在缺少硬件文件时拒绝构建正式系统；SSH 支持安装期设置密码（`admin.allowPasswordAuth = true`），若关闭密码登录则必须填写 `admin.authorizedKeys`。
它不包含无确认的清盘命令；`homelab-install` 会显示磁盘清单、硬拦截受保护数据盘 UUID，并要求输入大写 `YES` 后才会分区。

## HarborDesk UI 升级与维护

实机 `10.10.10.10` 可直接通过 Web UI 完成日常升级、回滚、旧世代清理与电源管理：

1. 打开 `http://10.10.10.10` 并登录管理员账号，进入 **控制面板 → 系统更新**。
2. 确认顶部显示 **Git 工作区干净**、**nvd 已就绪** 及足够的根分区可用空间。
3. **日常配置 / HarborDesk 升级**：建议先点 **「拉取并预构建」**（`git pull --ff-only` + `nix build` + 测试 + `nvd diff`，不切换系统），确认无误后再点 **「拉取更新并切换」** 并输入 `SWITCH` 确认。
   - 升级任务运行在独立瞬态单元 `harbordesk-nixos-job.service` 中，切换期间重启 `harbordesk` 与 `harbordesk-syshelper` 不会中断。
   - `nixos/flake.nix` 跟踪 `nixos-26.11` 稳定分支并由 `nixos/flake.lock` 锁定提交，可通过 **「更新 `flake.lock` 并切换」** 拉取小版本与安全更新；跨大版本升级建议先在开发机切换分支、经 VMware 验证后推送再拉取切换。
4. **对比、回滚与清理**：在世代列表中可点 **「对比差异」**（`nvd diff`）或 **「回滚至此世代」**（输入 `ROLLBACK`）；定期点 **「清理旧世代 (GC)」**（输入 `GC`）释放空间。回滚仅恢复系统与软件包，不影响数据库和容器数据。
5. **桌面右上角 → 电源与重启**：支持延迟 5 秒、倒计时内可取消的 **重启服务器**（输入 `REBOOT`）与 **关闭服务器**（输入 `POWEROFF`）；升级、回滚或 GC 执行期间自动锁定。

完整步骤（含离线 ISO 装机后接入 Git 与故障排查）见 [实机升级与维护手册](docs/NIXOS_UPGRADE.md)。

## 验证

在具备 Nix 和虚拟化支持的 x86_64 Linux 上，从仓库根目录运行：

```bash
nix --extra-experimental-features 'nix-command flakes' flake lock path:./nixos
nix --extra-experimental-features 'nix-command flakes' build --no-link path:./nixos#checks.x86_64-linux.storage
```

测试只格式化它创建的临时虚拟机磁盘，不访问宿主机的数据盘。
它覆盖缺盘、错误 UUID、正确挂载，以及卸载数据盘后停止依赖服务。

## 项目范围

本项目包含 NixOS 主机配置、模块、锁文件、测试及中文运维文档。
Ansible、Terraform 和旧安装脚本保留在原项目，不属于本项目。
