# NixOS 原生集成说明（方案 A）

本目录提供与 `10.10.10.10`（`nixos-homestead`）对接的参考模块，主进程 `harbordesk` 保持非 root 隔离运行（`User=sean`、`NoNewPrivileges=true`、`ProtectSystem=full`），仅额外授予 `CAP_NET_BIND_SERVICE` 以监听 `80` 等低位端口；宿主机管理操作通过受限 Unix Socket 交给 `harbordesk-syshelper`。

生产主机的声明式管理端口为 `80`，防火墙仅在可信接口放行该端口。已有实例的网页设置保存在数据库中，优先于默认端口；切换现有实例时需同步保存管理端口并重启工作台。后续通过网页选择其他端口时，仍需同步调整主机声明式端口及防火墙配置。

## 1. 引入 `harbordesk-syshelper.nix`

将正式模块 [nixos/modules/harbordesk-syshelper.nix](../../../../modules/harbordesk-syshelper.nix) 引入主机配置（原参考副本已移除以避免与正式模块漂移），并确保主机配置提供以下 `host.*` 选项：

| 选项 | 必需 | 说明 |
| --- | --- | --- |
| `host.harbordesk.enable` | 是 | 是否启用 HarborDesk 及 `harbordesk-syshelper` |
| `host.storage.enable` | 是 | 是否启用主存储池（模块在两者同时为 `true` 时生效） |
| `host.storage.mountPoint` | 是 | 主存储挂载点，状态目录位于 `${mountPoint}/appdata/harbordesk/syshelper` |
| `host.admin.name` | 是 | 允许连接 Unix Socket 的管理组名 |
| `host.ssdData.mountPoint` | 否 | SSD 数据挂载点，默认 `/srv/data-ssd`（用于保护 Docker rootfs 所在磁盘） |

此外，模块依赖 `homelab-storage-ready.service` 和 `NetworkManager.service`，并自动安装 `smartmontools`、`gptfdisk`、`mergerfs`、`fuse3`。

### 替换占位符 `helperBin`

模块中的 `helperBin = "/usr/local/bin/harbordesk-syshelper"` 仅为占位符。实际接入 `nixos-homestead` 时，请先打包 `cmd/harbordesk-syshelper`，再将其替换为对应的 Derivation 输出路径，例如：

```nix
helperBin = "${pkgs.harbordesk-syshelper}/bin/harbordesk-syshelper";
# 或者直接引用仓库内本地包：
# helperBin = "${pkgs.callPackage ../../packages/harbordesk-syshelper { }}/bin/harbordesk-syshelper";
```

## 2. 调整 `modules/samba.nix` 启动脚本优先级

将 `homelab-smbd-start` 中的配置选择顺序调整为：

```sh
cfg="/etc/samba/smb.conf"
managed="/srv/storage/appdata/harbordesk/syshelper/samba/smb.conf"
if [ -f "$managed" ]; then
  cfg="$managed"
elif [ -f /run/homelab/smb.conf ]; then
  cfg="/run/homelab/smb.conf"
fi
exec ${config.services.samba.package}/sbin/smbd --foreground --no-process-group -s "$cfg"
```

这样既与 `/run/homelab/smb.conf` 单网口故障回退隔离（不会被 `clear_fallback_state()` 误删），又能在网页端保存后立即生效且重启保留。

## 3. 安全红线

- `/srv/storage/appdata/harbordesk/syshelper` 必须保持 `root:root 0750`，防止非特权主进程绕过 Helper 校验直接篡改配置。
- `harbordesk-syshelper` 硬拦截承载 `/`、`/boot`、`/nix/store`、`[SWAP]`、`/srv/storage`、`/srv/data-ssd`、HarborDesk 数据目录与 Docker rootfs 的任何分区或整块父盘。
- 磁盘格式化仅支持 `ext4` / `xfs`，不包含 `btrfs`、`RAID` 或机械盘休眠控制。
- 修改 NetworkManager 配置默认启用 **60 秒失联自动回滚**。
