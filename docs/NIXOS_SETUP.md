# NixOS 安装与运维说明

配置已在独立 VMware 虚拟机及实机部署验证；重新安装时仍需按实际磁盘和硬件核对。

## 0. 使用定制安装 ISO 一键部署（推荐）

本项目提供了定制安装镜像配置 [iso.nix](../nixos/installer/iso.nix) 和自动分区安装向导 [homelab-install.sh](../nixos/installer/homelab-install.sh)：

1. 在具备 Nix 的 `x86_64-linux` 主机上构建 ISO（不含 VM 私有配置）：
   ```bash
   nix --extra-experimental-features 'nix-command flakes' build --no-link --print-out-paths path:./nixos#installerIso
   ```
2. 将生成的 `.iso` 写入 U 盘（或放入 Ventoy），以 UEFI 模式（关闭 Secure Boot）启动目标机器。
3. 以 UEFI 模式启动后，`tty1` 会**自动启动 `sudo homelab-install` 向导**（无需手动敲命令；如需重试或预览，仍可手动执行 `sudo homelab-install` / `sudo homelab-install --dry-run`）。ISO 已内置 `homeserver` 预构建闭包与 `nixpkgs` 源码，向导会优先尝试**纯离线安装**，仅当硬件扫描引入了未内置的额外模块/包时才会回退在线拉取。
4. 向导会：
   - 自动匹配 512G 系统盘（默认 `UMISRPEYJ512MML1QWQ` / `5CDFB805B1C0282D`，可通过 `--expected-model` / `--expected-serial` 或同名环境变量覆盖），记录内核 `diskseq` 身份并在清盘前再次复核设备身份、挂载状态和受保护 UUID（默认 `1b56c28a-d39c-4677-847d-6d77b1c22979`，可通过 `--protected-uuid` / `PROTECTED_DATA_UUID` 覆盖）。也支持 `--recover /path/nas.zip` 灾难恢复（详见 [NAS_RECOVERY.md](NAS_RECOVERY.md)）。
   - 选择网络模式（默认静态 IP，也支持 DHCP）：交互设置 IPv4 地址、子网掩码（支持 `255.255.255.0` 或 `/24`）、网关与 DNS（逗号或空格分隔）。
   - 交互设置统一管理员用户名（无默认 `admin`，禁止保留系统名）和密码（至少 6 位，两次确认）；该账号密码同时用于 Linux SSH/`sudo`、Samba 和 HarborDesk 首次启动管理员（明文密码不会写入 `settings.nix` 或 `/nix/store`，而是写入一次性 `0600` 引导文件并在首次生效后自动删除）。
   - 输入大写 `YES` 后自动划分：`p1`（1G FAT32 `/boot`）、`p2`（`8G` swap，小盘为 `2G`）、`p3`（96G ext4 `/`）、`p4`（剩余空间 XFS `/srv/data-ssd`，512G 盘约 `372G`）。
   - 生成仅包含 `/`/`/boot`/`swap` 的 `hardware-configuration.nix`，写入包含静态网络（NetworkManager `ensureProfiles`）或 DHCP、`admin.name`、`allowPasswordAuth = true`、1.8T XFS 主盘自动挂载、`ssdData`（`p4`）、多共享 Samba（`data`/`media`/`public`）和 HarborDesk（局域网 `0.0.0.0:80` + 防火墙放行 `80` + 默认挂载整块主数据盘 `storage:/srv/storage:rw` + FFmpeg）的 `settings.nix`。
   - 调用 `nixos-install`，写入管理员 SSH/`sudo` 密码及一次性 Samba/HarborDesk 引导凭据，然后交互设置 `root`（仅本地恢复）密码。
5. 重启拔掉 U 盘，使用 `ssh <用户名>@<服务器IP>` 登录即可。首次启动时 `samba-smbd` 会自动导入密码并删除 `/etc/homelab/samba-bootstrap.pass`，`harbordesk` 会在管理员账号初始化成功后自动删除 `/etc/homelab/harbordesk-bootstrap.env`（无需手动执行 `smbpasswd` 或重复在网页创建管理员）。
6. **后续插入 1.8T XFS 原盘（`1b56c28a-d39c-4677-847d-6d77b1c22979`）**：无论关机接入还是开机后热插拔，udev 规则都会自动挂载到 `/srv/storage` 并拉起 Samba、Docker（`/srv/data-ssd/docker`）与 HarborDesk。
7. 按你的规划将原有 Unraid 目录中的 `99:100` 归属调整为 `1000:1000` 后，局域网直接访问 `http://<服务器IP>` 即可（`v1.1.9` 起已移除 Linky 反向代理与 `7999` 端口）。

---

## 1. 准备系统盘和硬件配置（手动方式）

使用 NixOS 26.11 的 x86_64 安装镜像，以 UEFI 模式启动。
默认使用 systemd-boot；如开启了 Secure Boot，需要先关闭或另行配置受信任的引导链。
系统盘与数据盘独立，条件允许时先断开数据盘，只完成系统安装。

按官方手册准备系统根分区和 EFI 系统分区，将它们分别挂载到 `/mnt` 和 `/mnt/boot`。
这里不提供带猜测设备名的格式化命令。数据盘不要参与安装器的分区或清盘步骤。
如果采用不同的 EFI 挂载点，需同步设置 `boot.loader.efi.efiSysMountPoint`。

将本项目放到 `/mnt/etc/nixos/nixos-homestead`。
以下命令在安装环境以 root 执行，且以该路径为例：

```bash
nixos-generate-config --root /mnt
cd /mnt/etc/nixos/nixos-homestead
cp /mnt/etc/nixos/hardware-configuration.nix nixos/hosts/homeserver/hardware-configuration.nix
```

检查生成文件中的根分区和 EFI 分区是否确实属于系统盘。
初次生成硬件配置时不要挂载数据盘，避免它被同时写入两处文件系统配置。

## 2. 填写管理员配置

编辑 `nixos/hosts/homeserver/settings.nix`：

- `admin.name` 设置为需要的管理员名。
- `admin.authorizedKeys` 填入管理电脑的完整 SSH 公钥；不要填私钥。
- 暂时保持 `storage.enable = false`。
- 网络使用 NetworkManager，普通有线网络自动获取地址；无线网络需另外配置连接。

配置中的 UID/GID 默认为 1000，启用已有数据前要核对原有文件的实际归属。
没有硬件文件或 SSH 公钥时，正式系统构建会被断言阻止。

## 3. 锁定、构建和安装

从仓库根目录运行：

```bash
nix --extra-experimental-features 'nix-command flakes' flake lock path:./nixos
nix --extra-experimental-features 'nix-command flakes' build --no-link path:./nixos#nixosConfigurations.homeserver.config.system.build.toplevel
nixos-install --option experimental-features 'nix-command flakes' --flake path:./nixos#homeserver
```

使用 `path:` 是为了把已复制到目录、尚未提交的硬件文件也纳入构建。
项目已包含验证过的 `nixos/flake.lock`；新生成的硬件配置需要进入自己的配置仓库。
`nixos-install` 会交互设置 `root` 密码；`admin.allowPasswordAuth = true` 仅允许普通管理员通过 SSH 密码登录，`root` SSH 密码登录默认关闭（`prohibit-password`），需显式设置 `admin.allowRootPasswordLogin = true` 才会允许。

在卸载安装目标和重启前，为管理员设置 sudo 所需的本地密码：

```bash
nixos-enter --root /mnt -c 'passwd admin'
```

如果修改了 `admin.name`，命令中的用户名也要相应修改。
完成后按安装手册卸载并重启，验证管理员 SSH 登录和 sudo。

## 4. 接入真实数据盘

重新接入数据盘，收集信息：

```bash
lsblk -o NAME,PATH,SIZE,TYPE,FSTYPE,LABEL,UUID,MOUNTPOINTS
ip -br link
```

先确认原有文件系统、内容和所有权；需要查看旧数据时先只读挂载，不重新创建文件系统。
如数据盘有多个分区，当前配置只选择其中一个已确认的数据分区，其他分区保持不变。
在 `settings.nix` 中填写：

- `storage.uuid`：实际主数据分区（1.8T XFS）的文件系统 UUID，不是整盘标识或 PARTUUID。
- `storage.fsType`：实际文件系统类型，目前支持 `ext4`、`xfs`、`btrfs`（1.8T 盘为 `xfs`）。
- `admin.uid`、`admin.gid`：与 1.8T 盘原有文件归属匹配的值（先只读挂载执行 `ls -ln /srv/storage` 查看；Unraid 常见为 `99:100`）。
- `samba.trustedInterfaces`：实际局域网接口名。
- `samba.shares`：默认为 `data`、`media`、`public`（相对 `storage.mountPoint`）。
- `samba.discovery`：默认启用 `Avahi`（mDNS `<hostName>.local`）与 `samba-wsdd`（Windows 网络自动发现），可通过 `enable` / `avahi` / `wsdd` 开关。
- `samba.recycle`：默认启用 `vfs_recycle` 回收站（`dirName = ".smb_recycle"`，`retentionDays = 30`），每日定时清理过期文件。
- `storage.enable = true`。
- 若已划分副数据分区（如 512G 系统盘剩余 `p4`），再填写 `ssdData.uuid`、`ssdData.fsType` 并将 `ssdData.enable = true`。

按实际目录处理 `data`、`media`、`public`、`system/harbordesk` 和 `stacks`；启用 `ssdData` 后，服务会自动在缺失时创建 `/srv/data-ssd/docker` 和 `/srv/data-ssd/files`。
若从旧版 `/srv/storage/appdata/harbordesk` 迁移，模块不会自动搬迁数据：请先停止 `harbordesk` 与 `harbordesk-syshelper`，保留属主和权限后将其复制/移动至 `/srv/storage/system/harbordesk`，或在 `settings.nix` 中设置 `harbordesk.dataDir = "/srv/storage/appdata/harbordesk"`。
如果数据盘中原本已有旧服务创建的 `stacks` 目录（通常属主为 `root` 且权限为 `0700`），配置不会自动递归改权限，需要按需通过管理员属主（`${admin.name}`）或 ACL 授权读写。
配置只创建缺失目录，不会自动搬迁原有文件，也不会递归改权限。
Btrfs 多子卷、加密数据分区或其他文件系统需要补充对应挂载/解锁配置，再启用服务。

从系统中的仓库根目录构建并切换：

```bash
sudo nixos-rebuild build --flake path:./nixos#homeserver
sudo nixos-rebuild switch --flake path:./nixos#homeserver
```

安装完成后仓库路径是 `/etc/nixos/nixos-homestead`。
初次安装和启用数据盘时保留本地控制台，确认挂载与管理入口正常后再结束维护。

## 5. 设置 Samba 和 HarborDesk

使用定制 ISO 安装时，Samba 密码和 HarborDesk 管理员账号会在首次启动时自动按安装向导中输入的用户名和密码初始化，可跳过本节的 `smbpasswd` 和网页初始向导步骤。

手动安装时，在服务器上交互设置 Samba 密码：

```bash
sudo smbpasswd -a <用户名>
```

用户名随 `admin.name` 调整。Samba 账号数据库与 Linux 登录密码独立。
使用服务器 IP、mDNS 主机名（如 `homeserver.local`）或局域网自动发现访问 `data`、`media`、`public` 共享（均要求 `admin.name` 登录，含 `public`）。
默认已启用 `Avahi`（mDNS 广播 `_smb._tcp` 与 HarborDesk `_http._tcp`）和 `samba-wsdd`（Windows 文件资源管理器“网络”自动发现），仅在 `samba.trustedInterfaces` 上放行 UDP `5353`、`3702` 和 TCP `5357`；可通过 `homestead.samba.discovery.{enable,avahi,wsdd}` 控制。
同时默认启用 Samba `vfs_recycle` 回收站（`homestead.samba.recycle.{enable,retentionDays,dirName}`，默认在每个共享下保留 `.smb_recycle/` 30 天并由 `homelab-smb-recycle-cleanup.timer` 每日自动清理过期文件与空子目录）。
例如 Windows 访问 `\\服务器IP\data`、`\\homeserver.local\media` 或直接在“网络”中双击服务器图标。

浏览器可直接访问 `http://<服务器IP>`（`harbordesk.host = "0.0.0.0"`）。若将 `harbordesk.host` 改回 `127.0.0.1`，可在管理电脑建立 SSH 隧道访问：

```bash
ssh -N -L 8090:127.0.0.1:80 <用户名>@服务器IP
```

然后访问 `http://127.0.0.1:8090`。手动安装且未提供 `/etc/homelab/harbordesk-bootstrap.env` 时，可通过首次启动向导创建 HarborDesk 管理员账号。
HarborDesk 默认以 `admin.name`（`1000:1000`，附加组 `docker`，`UMask = 0007`，`AmbientCapabilities = [ "CAP_NET_BIND_SERVICE" ]`，`NoNewPrivileges = false` 以支持内置 Web 终端执行 `sudo -i` / `su`）运行，与 Samba 登录账号完全一致，避免共享目录双向权限冲突。
HarborDesk 的应用栈目录为 `/srv/storage/stacks`，数据目录默认为 `/srv/storage/system/harbordesk`（可通过 `harbordesk.dataDir` 自定义，含默认为空的 `mounts/`、`runtime/alert-queue/` 和 `syshelper/`）。
HarborDesk 默认挂载整块主数据盘 `storage:/srv/storage:rw`（即使数据盘没有 `data`/`media`/`public` 子目录也能正常工作；如需限定子目录可通过 `harbordesk.defaultMounts` 自定义）。FileShelf 搜索索引会自动跳过 `appdata`、`system`、`cache`、`backups`、`lost+found`、`@eaDir`、`$RECYCLE.BIN`、`syshelper` 及 `dataDir`，Samba 亦禁止导出 `system/` 与 HarborDesk 数据目录；同时默认启用 `ffmpeg` 视频缩略图支持。
HarborDesk 默认监听 `0.0.0.0:80`，并在 `samba.trustedInterfaces` 上放行 `80`（`v1.1.9` 起已移除 Linky 反代与 `7999` 端口）。
如需关闭视频缩略图，可将 `settings.nix` 中的 `harbordesk.enableFFmpeg` 设为 `false`。

运维健康检查：

```bash
curl --fail http://127.0.0.1:80/healthz
sudo -u <用户名> harbordesk --healthcheck
```

HarborDesk 已合并到本项目，源码位于 `nixos/packages/harbordesk/src/`。更新时直接修改这里的代码和 `VERSION`，先运行 `nix build --no-write-lock-file path:./nixos#harbordesk`，再执行 `nixos-rebuild switch --flake path:./nixos#homeserver`。Nix 自动构建前端、主程序和 syshelper；修改依赖时需同步更新 Go/npm 锁文件及包定义中的固定依赖哈希，详见 [源码说明](../nixos/packages/harbordesk/SOURCE.md)。

每个应用需要持久化的目录都应在 Compose 中明确绑定到数据盘。
Docker 网桥内的容器可以通过宿主机 IP 和已发布的 TCP/UDP 端口访问容器服务。
`homelab-docker-published-fw.service` 每 5 秒同步运行中容器的端口映射，并在防火墙重载后恢复规则；
只放行 Docker 网桥进入的已发布端口，保留显式绑定的宿主机地址限制，不放行仅绑定回环地址的端口。
同一 Docker 网络内也可直接使用 Compose 服务名与容器端口访问。

启用 `ssdData`（定制 ISO 安装器默认启用）时，Docker `data-root` 位于 `/srv/data-ssd/docker`（`ssdData` 挂载不启用 `nosuid`，以满足容器构建/运行期 helper 需求）；未启用 `ssdData` 时，Docker 镜像、容器状态及未另行配置的命名卷/匿名卷位于系统盘 `/var/lib/docker`。
仅保留主数据盘不能恢复 Docker 卷；已有卷需先迁移或独立备份，再重装系统。

## 6. 缺盘恢复与检查

缺盘时基础系统仍可启动，但 Samba 和 Docker 会等待或启动失败。
通过 SSH 或本地控制台排查：

```bash
findmnt --mountpoint /srv/storage
systemctl status srv-storage.mount homelab-storage-ready.service docker.service harbordesk.service samba-smbd.service
journalctl -u homelab-storage-ready.service -b
```

修复磁盘后重新启动挂载并确认 UUID，再恢复依赖服务：

```bash
sudo systemctl reset-failed
sudo systemctl start srv-storage.mount
sudo systemctl start homelab-storage-ready.service
sudo systemctl start docker.service harbordesk.service samba-smbd.service
```

如果关闭了某个服务，恢复时只启动已启用的单元。
如果修改了 `storage.mountPoint`，挂载单元名也会改变；上述名字对应默认 `/srv/storage`。
这些命令不替代磁盘故障诊断或文件系统修复。

## 7. 自动化测试、升级和备份

在具备 Nix 与虚拟化支持的 x86_64 Linux 上，从仓库根目录运行：

```bash
nix --extra-experimental-features 'nix-command flakes' build --no-link path:./nixos#checks.x86_64-linux.storage
```

该测试仅在临时虚拟机内格式化测试盘，覆盖缺盘、错误 UUID、正确挂载和卸载时停止依赖服务。
该自动化 QEMU 测试已通过求值，尚未实际执行；独立 VMware 虚拟机的手工端到端验证已完成，见 [验证记录](VMWARE_VALIDATION.md)。

`nixos/flake.nix` 跟踪 `nixos-26.11` 稳定分支并由 `nixos/flake.lock` 锁定已验证提交。
小版本/安全更新可执行 `nix flake update nixpkgs --flake path:./nixos`；跨大版本升级时再修改 `nixos/flake.nix` 中的分支，先构建并验证，再执行 `nixos-rebuild switch`。
保留 `system.stateVersion = "26.11"`，除非已读懂对应状态迁移的影响。

系统维护项可通过 `homestead.maintenance.*` 配置（包括 `gc`、`optimise`、`journald`、`fstrim`、`smartd` 和 `unitAlerts`）。其中 `smartd` 始终通过 `harbordesk-smartd-notify` 将告警写入 HarborDesk `alert-queue`；若同时设置了 `maintenance.smartd.email`，也会尝试通过 `sendmail` 并发发送邮件（缺少 `sendmail` 时会记录告警日志且不影响队列入队）。`unitAlerts` 默认启用（`harbordesk-unit-alert@%n.service`），当受监控的关键 systemd 服务失败时，会自动采集最近 10 行 `journalctl` 日志并原子写入 `alert-queue`（`event: "systemd"`）。

系统配置需要回退时可使用：

```bash
sudo nixos-rebuild switch --rollback
```

这不会回滚数据库、Compose 应用数据或 Docker 镜像。启用正式应用前，另外完成独立备份与恢复演练。

## 8. 换主板/换电脑迁移（双网卡安全回退）

将系统盘与数据盘直接移至另一台电脑时，配置、账号密码、Samba/HarborDesk 数据和按 UUID 挂载的数据盘都会保留。
针对新主板 PCIe 网卡改名的问题，已内置 `homelab-net-fallback.service`（[net-fallback.nix](../nixos/modules/net-fallback.nix)）：

- 原 `settings.nix` 中的网卡名仍存在时，完全按声明式配置运行，不做任何改动。
- 原网卡名已不存在时（例如换了主板），等待物理有线网卡协商链路（排除 `lo`/Wi-Fi/Docker 网桥）：
  - **仅有一根网线连通**（`carrier=1`）：自动在运行期将该静态 IP/网关/DNS（若为 `static` 模式）、Samba `interfaces`（`/run/homelab/smb.conf`）及防火墙 TCP `445`/`80` 切到该网卡。
  - **双网口同时插线**（或无网线连通）：拒绝盲猜，保持防火墙与 Samba 收敛并记录日志，避免把服务误暴露到错误网口或 WAN。
- 永久固化新网卡名：登录后用 `ip -br link` 查新网卡名，修改 `settings.nix` 中的 `network.interface` 与 `samba.trustedInterfaces`，执行 `sudo nixos-rebuild switch --flake path:/etc/nixos/nixos-homestead/nixos#<flakeAttr>`（通用模板为 `homeserver`，实机 `10.10.10.10` 为 `homeserver-prod`）。

## 9. Docker 网络与宿主机防火墙联动

[containers.nix](../nixos/modules/containers.nix) 内置的 `homelab-docker-host-fw.service` 与 [docker-published-firewall.nix](../nixos/modules/docker-published-firewall.nix) 共同维护四条防火墙链（每 5 秒同步，防火墙重载后自动恢复）：

1. **`homelab-docker-host`**（受 `docker.autoAllowHostNetwork` 控制，默认 `true`）：检测运行中 `network_mode: host` 容器实际监听的非回环 TCP/UDP 端口（自动跳过 `127.*` / `::1`），以及 HarborDesk 实时管理端口，在受信任局域网网卡（或方案 A 回退网卡）上放行，容器停止后自动撤销。
2. **`homelab-docker-trusted`**（受 `docker.allowBridgeHostAccess` 控制，默认 `true`）：通过 `docker network ls --filter driver=bridge` 动态解析所有 Docker 桥接网卡（`docker0`、`br-*` 与自定义桥接名），自动放行桥接容器访问 HarborDesk 实时监听端口、Samba（`445`）和宿主机网络容器端口。这样像 `mirage` 等桥接模式 VPN/WireGuard 网关容器无需硬编码网卡名即可访问 `http://10.10.10.10` 与 `\\10.10.10.10`。如需隔离桥接容器，可在 `settings.nix` 中设置 `docker.allowBridgeHostAccess = false;`。
3. **`homelab-macvlan-host`**：按 `/run/harbordesk-macvlan/routes` 维护 macvlan 宿主机互通 shim 网卡的访问规则（ICMP、HarborDesk、Samba `445` 及宿主机网络容器端口）。
4. **`homelab-docker-pub`**：允许同网桥容器通过宿主机 IP 访问已发布端口，保留显式绑定的宿主机地址限制，不放行仅绑定回环地址的端口。

如需关闭 `network_mode: host` 自动放行，在 `settings.nix` 中添加 `docker.autoAllowHostNetwork = false;` 后执行 `nixos-rebuild switch`。
