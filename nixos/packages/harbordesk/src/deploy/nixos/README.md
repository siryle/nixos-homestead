# NixOS 原生集成说明（方案 A）

本目录提供与 `nixos-homestead` 对接的参考说明。主进程 `harbordesk` 保持非 root 隔离运行（`User=<admin.name>`、`NoNewPrivileges=true`、`ProtectSystem=full` 及多项 systemd 沙箱指令），仅额外授予 `CAP_NET_BIND_SERVICE` 以监听 `80` 等低位端口；宿主机管理操作通过受限 Unix Socket 交给 `harbordesk-syshelper`。

生产主机的声明式管理端口为 `80`，防火墙仅在可信接口放行该端口。已有实例的网页设置保存在数据库中，优先于默认端口；切换现有实例时需同步保存管理端口并重启工作台。后续通过网页选择其他端口时，仍需同步调整主机声明式端口及防火墙配置。

## 1. 引入 `harbordesk-syshelper.nix`

将正式模块 [nixos/modules/harbordesk-syshelper.nix](../../../../modules/harbordesk-syshelper.nix) 引入主机配置（原参考副本已移除以避免与正式模块漂移），并确保主机配置提供以下 `options.homestead.*` 选项：

| 选项 | 必需 | 说明 |
| --- | --- | --- |
| `options.homestead.harbordesk.enable` | 是 | 是否启用 HarborDesk 及 `harbordesk-syshelper` |
| `options.homestead.storage.enable` | 是 | 是否启用主存储池（模块在两者同时为 `true` 时生效） |
| `options.homestead.storage.mountPoint` | 是 | 主存储挂载点，数据与状态目录默认位于 `${mountPoint}/system/harbordesk`（`syshelper` 状态位于 `${mountPoint}/system/harbordesk/syshelper`） |
| `options.homestead.admin.name` | 是 | 允许连接 Unix Socket 的管理组名 |
| `options.homestead.ssdData.mountPoint` | 否 | SSD 数据挂载点，默认 `/srv/data-ssd`（用于保护 Docker rootfs 所在磁盘） |

此外，模块依赖 `homelab-storage-ready.service` 和 `NetworkManager.service`，并自动安装 `smartmontools`、`gptfdisk`、`mergerfs`、`fuse3`、`nvd`。

正式模块直接引用 `harbordesk` 包输出中的 `bin/harbordesk-syshelper`（无需手动替换占位符路径）。

## 2. `modules/samba.nix` 启动脚本优先级

正式模块 `nixos/modules/samba.nix` 的 `homelab-resolve-smb-config` 已按以下优先级选择配置（并校验托管配置中的网卡是否存在）：

1. `/srv/storage/system/harbordesk/syshelper/samba/smb.conf`（网页端托管且声明网卡存在时；旧路径 `/srv/storage/appdata/harbordesk/syshelper/samba/smb.conf` 仍受保护）
2. `/run/homelab/smb.conf`（单网口故障回退）
3. `/etc/samba/smb.conf`（声明式默认配置）

## 3. 安全红线

- `/srv/storage/system/harbordesk/syshelper`（及旧路径 `/srv/storage/appdata/harbordesk/syshelper`）必须保持 `root:root 0750`，防止非特权主进程绕过 Helper 校验直接篡改配置。
- `harbordesk-syshelper` 硬拦截承载 `/`、`/boot`、`/nix/store`、`[SWAP]`、`/srv/storage`、`/srv/data-ssd`、HarborDesk 数据目录与 Docker rootfs 的任何分区或整块父盘，并禁止将 `/srv/storage/system`、`/srv/storage/system/harbordesk`、`/srv/storage/appdata/harbordesk`、`/var/lib/harbordesk` 及配置的 `DataDir` 导出为 SMB 共享。
- 磁盘格式化仅支持 `ext4` / `xfs`，不包含 `btrfs`、`RAID` 或机械盘休眠控制。
- 修改 NetworkManager 配置默认启用 **60 秒失联自动回滚**。
