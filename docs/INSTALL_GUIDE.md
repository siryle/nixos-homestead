# 安装与部署指南

本文覆盖两种安装方式（推荐定制离线 ISO 一键安装）、数据盘接入、初始服务设置、换主板网卡回退与缺盘排障。设计原理见 [系统架构与设计](ARCHITECTURE.md)，日常升级见 [升级、回滚与维护](UPGRADE_AND_MAINTENANCE.md)。

---

## 1. 离线 ISO 一键部署（推荐）

### 1.1 构建并启动镜像

在具备 Nix 的 `x86_64-linux` 主机上构建镜像（不含私有配置）：

```bash
nix --extra-experimental-features 'nix-command flakes' build --no-link --print-out-paths path:./nixos#installerIso
```

也可直接运行一键发布脚本导出并校验 SHA-256：

```powershell
.\scripts\deploy-from-vm.ps1 -BuildIso -SkipProd
```

将 `.iso` 写入 U 盘（或放入 Ventoy），以 **UEFI 模式（关闭 Secure Boot）** 启动目标机。启动后 `tty1` 会自动拉起 `sudo homelab-install` 向导（也可手动执行 `sudo homelab-install --dry-run` 预览）。

> ISO 内置预构建闭包与 `nixpkgs` 源码，优先纯离线安装；仅在硬件扫描引入未内置依赖时回退在线拉取。

### 1.2 向导执行内容

1. **磁盘识别与保护**：默认匹配 512G 系统盘（`UMISRPEYJ512MML1QWQ` / `5CDFB805B1C0282D`，可用 `--expected-model` / `--expected-serial` 覆盖），记录内核 `diskseq` 并在清盘前再次复核设备身份、挂载状态和受保护 UUID（默认 `1b56c28a-d39c-4677-847d-6d77b1c22979`，可用 `--protected-uuid` 覆盖）。
2. **网络设置**：默认静态 IP（也支持 DHCP），交互输入 IPv4、掩码（`255.255.255.0` 或 `/24`）、网关与 DNS。
3. **统一管理员账号**：交互设置用户名（禁止保留系统名）与密码（至少 6 位，两次确认），同时用于 SSH/`sudo`、Samba 和 HarborDesk 首次管理员。明文密码不写入 `settings.nix` 或 `/nix/store`，而是写入一次性 `0600` 引导文件并在首次生效后自动删除。
4. **分区与安装**：输入大写 `YES` 后划分 `p1`（1G FAT32 `/boot`）、`p2`（`8G` swap，小盘自动降为 `2G`）、`p3`（96G ext4 `/`）、`p4`（剩余空间 XFS `/srv/data-ssd`，512G 盘约 `372G`），生成 `hardware-configuration.nix` 与 `settings.nix`，最后交互设置 `root` 密码。
5. **首次启动**：拔掉 U 盘重启，首次启动自动完成 Samba 与 HarborDesk 管理员初始化并清理引导文件。后续接入 1.8T XFS 原盘时，udev 会自动挂载到 `/srv/storage` 并拉起全部依赖服务。

> 若是**更换系统盘的灾难恢复**，请使用 `homelab-install --recover /path/nas.zip`，详见 [存储管理、日常功能与灾难恢复](STORAGE_AND_RECOVERY.md#3-更换系统盘离线灾难恢复)。

---

## 2. 手动安装方式

使用 NixOS 26.11 官方 `x86_64` ISO 以 UEFI 模式启动（建议先断开数据盘）。按官方手册将系统根分区和 EFI 分区挂载到 `/mnt` 与 `/mnt/boot`，将本项目放到 `/mnt/etc/nixos/nixos-homestead`：

```bash
nixos-generate-config --root /mnt
cd /mnt/etc/nixos/nixos-homestead
cp /mnt/etc/nixos/hardware-configuration.nix nixos/hosts/homeserver/hardware-configuration.nix
```

检查生成文件中只包含系统盘分区。然后编辑 `nixos/hosts/homeserver/settings.nix`：

- 设置 `admin.name`，填写 `admin.authorizedKeys`（若关闭 `admin.allowPasswordAuth` 则必填）；
- 暂时保持 `storage.enable = false`。

锁定并安装：

```bash
nix --extra-experimental-features 'nix-command flakes' flake lock path:./nixos
nix --extra-experimental-features 'nix-command flakes' build --no-link path:./nixos#nixosConfigurations.homeserver.config.system.build.toplevel
nixos-install --option experimental-features 'nix-command flakes' --flake path:./nixos#homeserver
nixos-enter --root /mnt -c 'passwd <用户名>'
```

重启后验证管理员 SSH 与 `sudo` 登录正常。

---

## 3. 接入真实数据盘

重新接入数据盘，查看真实信息：

```bash
lsblk -o NAME,PATH,SIZE,TYPE,FSTYPE,LABEL,UUID,MOUNTPOINTS
ip -br link
```

编辑 `settings.nix`（如为多机管理，建议像 `homeserver-prod` 一样独立建目录并设置 `harbordesk.flakeAttr`）：

| 字段 | 说明 |
| --- | --- |
| `storage.uuid` / `storage.fsType` | 主数据分区的文件系统 UUID 与类型（支持 `ext4`、`xfs`、`btrfs`） |
| `admin.uid` / `admin.gid` | 与现有文件归属匹配的值（先只读挂载用 `ls -ln /srv/storage` 核对；Unraid 常见为 `99:100`） |
| `samba.trustedInterfaces` | 实际局域网网卡名（如 `eno1`） |
| `samba.shares` | 默认 `data`、`media`、`public`（相对 `storage.mountPoint`） |
| `samba.discovery` | 默认开启 `Avahi` 与 `samba-wsdd` 局域网自动发现 |
| `samba.recycle` | 默认开启 `vfs_recycle`（`.smb_recycle`，保留 `30` 天，每日清理） |
| `ssdData.*` | 若划分了副数据分区（如 `p4`），填写 UUID 与类型并将 `ssdData.enable = true` |
| `storage.enable` | 核对无误后设为 `true` |

> **从旧目录迁移提示**：默认数据目录为 `/srv/storage/system/harbordesk`。若旧版位于 `/srv/storage/appdata/harbordesk`，系统**不会**自动搬迁——请先停服务手动迁移，或在 `settings.nix` 中显式设置 `harbordesk.dataDir = "/srv/storage/appdata/harbordesk"`。

构建并切换（建议保留本地控制台）：

```bash
cd /etc/nixos/nixos-homestead
sudo nixos-rebuild build --flake path:./nixos#<flakeAttr>
sudo nixos-rebuild switch --flake path:./nixos#<flakeAttr>
```

---

## 4. Samba 与 HarborDesk 初始设置

- **Samba 密码**：离线 ISO 装机会自动导入；手动安装需执行 `sudo smbpasswd -a <用户名>`。Windows 可直接访问 `\\<服务器IP>\data`、`\\homeserver.local\media` 或在“网络”中双击发现图标。
- **HarborDesk 入口**：浏览器访问 `http://<服务器IP>`（默认监听 `0.0.0.0:80`）。若改为 `127.0.0.1`，可用 SSH 隧道 `ssh -N -L 8090:127.0.0.1:80 <用户名>@<服务器IP>` 访问。
- **常用开关**：`harbordesk.enableFFmpeg`（视频缩略图，默认 `true`）、`harbordesk.cookieSecure`（纯 HTTPS 反代时设 `true`）、`harbordesk.trustedProxies`、`hardware.lecooEcHwmon`（Lecoo MINI PRO-AHP 风扇驱动）。
- **系统维护项**：通过 `homestead.maintenance.*` 配置 `gc`、`optimise`、`journald`、`fstrim`、`smartd` 与 `unitAlerts`。告警统一写入 `/var/lib/harbordesk-alerts`（兼容读取旧路径 `alert-queue`）；`smartd.email` 仅在配置了可用 `sendmail` 时同时发邮件。

健康检查命令：

```bash
curl --fail http://127.0.0.1:80/healthz
sudo -u <用户名> harbordesk --healthcheck
```

---

## 5. 换主板 / 网卡改名安全回退

直接迁移系统盘与数据盘到新硬件时，内置的 `homelab-net-fallback.service`（`nixos/modules/net-fallback.nix`）会处理网卡改名：

- 原配置的网卡仍存在 → 完全按声明式配置运行。
- 原网卡消失且**仅插了一根物理网线** → 自动将静态 IP/网关/DNS、Samba（`/run/homelab/smb.conf`）与防火墙 TCP `445` 切到该网卡（HarborDesk 管理端口由 `homelab-docker-host-fw` 动态联动放行）。
- **双网口同时插线或无网线** → 拒绝盲猜，保持防火墙收敛并记日志，防止误暴露服务。

登录后用 `ip -br link` 查新网卡名，更新 `settings.nix` 中的 `network.interface` 与 `samba.trustedInterfaces`，再执行：

```bash
sudo nixos-rebuild switch --flake path:/etc/nixos/nixos-homestead/nixos#<flakeAttr>
```

---

## 6. Docker 与防火墙配置要点

项目通过四条防火墙链自动联动（机制说明见 [系统架构与设计](ARCHITECTURE.md#6-docker-与宿主机防火墙设计)）：

- 常用开关：`docker.autoAllowHostNetwork`（默认 `true`）控制 `network_mode: host` 端口自动放行；`docker.allowBridgeHostAccess`（默认 `true`）控制全部 Docker 桥接容器访问 HarborDesk、Samba（`445`）和宿主机网络端口。
- 当你在公网通过桥接模式的 WireGuard/VPN 容器（如 `mirage`）访问 `http://10.10.10.10` 和 `\\10.10.10.10` 时，`allowBridgeHostAccess = true` 会自动放行该桥接网卡，无需硬编码容器名或网桥 ID。
- 如需排查生效规则：
  ```bash
  sudo iptables -S homelab-docker-trusted
  sudo iptables -S homelab-docker-host
  sudo iptables -S homelab-macvlan-host
  sudo iptables -S homelab-docker-pub
  ```

---

## 7. 缺盘恢复排查

缺盘时基础系统仍可启动，通过 SSH 或本地控制台查看状态：

```bash
findmnt --mountpoint /srv/storage
systemctl status srv-storage.mount homelab-storage-ready.service docker.service harbordesk.service samba-smbd.service
journalctl -u homelab-storage-ready.service -b
```

磁盘恢复后重新拉起服务：

```bash
sudo systemctl reset-failed
sudo systemctl start srv-storage.mount homelab-storage-ready.service
sudo systemctl start docker.service harbordesk.service samba-smbd.service
```

> 以上挂载单元名对应默认路径 `/srv/storage`；修改过 `storage.mountPoint` 时需相应替换。
