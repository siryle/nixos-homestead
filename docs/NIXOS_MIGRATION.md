# NixOS Homestead 架构与实施方案

## 已确定的范围

- 主系统为 NixOS，CPU 为 x86_64，内存为 16GB，使用 UEFI 启动。
- 实机 `10.10.10.10` 已完成部署并纳入 `nixos/hosts/homeserver-prod/` 管理（真实分区 UUID、`eno1` 静态地址、HarborDesk `v1.3.6`，见 [实机升级与维护手册](NIXOS_UPGRADE.md)）。
- 系统盘与数据盘属于不同物理磁盘。系统分区允许重装，数据分区必须保留。
- 保留 SSH、Samba、Docker，并使用 HarborDesk Linux 原生实现替代 Dockge；不保留 mdserver-web，不需要为面板部署 Debian 虚拟机。
- 通用模板 `nixos/hosts/homeserver/` 中的未知硬件信息仍保持为空，供离线 ISO 安装向导按目标机器现场生成，不推测磁盘 UUID、网卡名和分区布局；暂不启用 mergerfs。

主机配置位于 `nixos/`，安装步骤见 [NIXOS_SETUP.md](NIXOS_SETUP.md)。

## 管理边界

| 对象 | 管理方式 |
| --- | --- |
| 启动、网络、SSH、用户、防火墙 | NixOS 原生模块（含 `docker.autoAllowHostNetwork`、`docker.allowBridgeHostAccess`、macvlan 与同网桥发布端口规则） |
| 数据盘 | 主盘 `/srv/storage`（1.8T XFS）与可选副盘 `/srv/data-ssd`（512G 盘剩余 `p4`）均按真实分区 UUID 挂载，保留已有文件系统 |
| Samba | NixOS 原生服务，按 `samba.shares` 共享主盘 `data/`、`media/`、`public/`（需 `admin` 登录，不共享 `ssdData`），默认启用 `Avahi` / `samba-wsdd` 发现与 `vfs_recycle` 回收站 |
| Docker 引擎 | NixOS 模块（`modules/containers.nix`） |
| HarborDesk 原生服务 | 自定义包与 NixOS systemd 模块（`packages/harbordesk`、`modules/harbordesk.nix`） |
| 应用 Compose 栈 | 由 HarborDesk 内嵌的 StackPier 管理，每个栈保持唯一配置来源 |
| 凭据 | 在目标机器交互设置，不以明文写入 Nix 配置 |
| 备份 | 后续按实际应用配置独立备份目标与恢复流程 |

由 NixOS 管理的 HarborDesk 本身不通过 Docker 或 StackPier 再次创建。
需要 Git 管理应用栈时，将 StackPier 内的修改同步回对应 Compose 文件，避免两份独立配置。
本项目不部署 Dockge、1Panel 或第三方系统管理面板。

## 两阶段启用

第一阶段只安装基础系统。数据盘保持 `storage.enable = false`，Samba、Docker 和 HarborDesk 均不启动。
硬件文件必须在目标机器生成，管理员 SSH 公钥必须填写，才能构建正式系统。

第二阶段盘点真实数据分区，填写 UUID、文件系统类型、现有文件的 UID/GID，以及 Samba 的局域网接口。
确认无误后启用数据盘，相关服务才一并启用。还未准备好的服务可分别关闭。

不提供清空整盘的自动化分区模板。未来若增加自动分区，只能针对已经核实、允许清空的系统盘设计。
当前存储模块支持 ext4、XFS 和 Btrfs；遇到其他已有文件系统时，先评估兼容性，不格式化转换。
仅在确认需要合并多个数据分区后再增加 mergerfs。

## 防止缺盘时误写系统盘

数据盘使用 UUID 挂载到 `/srv/storage`（主盘）和可选的 `/srv/data-ssd`（副盘 `ssdData`），不使用设备名顺序或通配符。
`nofail` 允许缺盘时进入系统修复，但依赖数据的服务仍须等待真实挂载。

`homelab-storage-ready.service` 检查主盘挂载点与实际 UUID；启用 `ssdData` 时，新增 `homelab-data-ssd-ready.service` 检查副盘挂载点与实际 UUID。
Samba 只依赖 `homelab-storage-ready.service`（副盘异常不影响主盘共享）。
Docker 同时依赖 `homelab-storage-ready.service` 和（启用 `ssdData` 时的）`homelab-data-ssd-ready.service`，避免副盘缺盘时向系统盘写入。
Docker 关闭 live restore，因此停止引擎时不会有意保留其运行中的容器。
Docker 自己恢复历史容器的路径也受此依赖约束；HarborDesk 同时绑定 `docker.service` 与所需存储校验服务。

这些依赖处理挂载单元失效和设备移除时的停止顺序；它们不能消除硬盘 I/O 故障或损坏导致的数据丢失。
实际硬件上的拔盘、重启和恢复测试需在启用正式应用前执行。

## 数据目录

```text
/srv/storage/               # 1.8T XFS 主盘（Unraid 已有目录，保留原样）
  data/                     # Samba 共享 data
  media/                    # Samba 共享 media
  public/                   # Samba 共享 public（仍需 admin 登录）
  system/harbordesk/        # HarborDesk 配置、harbordesk.db、证书、任务、syshelper 与备份
    mounts/                 # FileShelf 自动扫描目录（默认为空，避免扫描 /mnt）
    runtime/alert-queue/    # 系统告警队列（smartd / nixos-action）
    syshelper/              # 特权助手状态、nixos-job.{json,log}、Samba 配置
  appdata/                  # 保留不动（若旧版曾位于 appdata/harbordesk，需手动迁移或用 harbordesk.dataDir 固定）
  stacks/                   # HarborDesk (StackPier) 管理的应用 Compose 栈
  backups/ domains/ isos/ lxc/   # 保持不动，不经 Samba 共享

/srv/data-ssd/              # 可选副盘（512G 系统盘剩余 p4，不开 Samba，挂载不启用 nosuid）
  docker/                   # Docker data-root（启用 ssdData 时）
  files/                    # 仅挂载给 HarborDesk FileShelf 使用（0770 ${admin.name}:${admin.name}）
```

HarborDesk 默认挂载整块主数据盘 `storage:/srv/storage:rw`（无需预先存在 `data`/`media`/`public` 子目录；可通过 `harbordesk.defaultMounts` 覆盖为显式子目录）。FileShelf 搜索索引会自动跳过 `appdata`、`system`、`cache`、`backups`、`lost+found`、`@eaDir`、`$RECYCLE.BIN`、`syshelper` 及 `harbordesk.dataDir`，Samba 也会阻止导出 `system/` 与 HarborDesk 数据目录。如需使用 `/srv/data-ssd/files` 可在 FileShelf 中按需添加。

不递归改写整个数据盘的所有者和权限。
服务首次启动时只创建缺失的必要目录；已有目录的内容与权限不由这些脚本批量调整。
现有数据需要按实际位置映射或迁移，不能假定已经位于以上目录。
HarborDesk 直接以原生进程运行在宿主机，Compose 中的绑定挂载使用真实宿主机路径。

## 管理入口

SSH 按 `admin.allowPasswordAuth` 控制普通用户密码登录；`root` SSH 密码登录默认关闭（`prohibit-password`），仅在显式设置 `admin.allowRootPasswordLogin = true` 时才允许（`homeserver-prod` 已启用）。
管理员保留正常登录 shell，sudo 使用目标机器上设置的管理员密码。

Samba 只监听指定局域网接口与回环接口，默认在该接口上开放 TCP `445`（SMB3 + 加密），并在启用 `homestead.samba.discovery` 时额外放行 `Avahi`（mDNS `homeserver.local`，UDP `5353`）与 `samba-wsdd`（Windows 网络自动发现，UDP `3702` / TCP `5357`）。
使用明确的管理员账号登录，无匿名共享；Samba 密码在目标机上交互创建。
所有托管共享默认启用 `vfs_recycle` 回收站（`homestead.samba.recycle`，默认目录 `.smb_recycle`，保留 `30` 天，由 `homelab-smb-recycle-cleanup.timer` 每日清理过期文件及空子目录）；HarborDesk 通过 `syshelper` 生成托管 `smb.conf` 时也会保留相同 `vfs_recycle` 配置。

HarborDesk 工作台默认监听 `0.0.0.0:80`，并在 `samba.trustedInterfaces`（实际局域网网卡）上放行 TCP `80`（`v1.1.9` 起已移除 Linky 反代及 `7999` 端口）。
`harbordesk.service` 以 `admin.name` 运行，持 `CAP_NET_BIND_SERVICE` 绑定 `80` 端口，并设置 `NoNewPrivileges = false` 以允许内置 Web 终端执行 `sudo -i` / `su`。
HarborDesk 通过附加组 `docker` 访问 Docker socket，可控制宿主机容器，因此只向可信管理员提供账号。

Docker 相关防火墙由四条独立链维护：
- `homelab-docker-pub`（`homelab-docker-published-fw.service`）：允许同网桥访问已发布端口。
- `homelab-docker-host`（`homelab-docker-host-fw.service`）：在受信任局域网网卡上放行 `network_mode: host` 容器端口与 HarborDesk 实时管理端口。
- `homelab-macvlan-host`（`homelab-docker-host-fw.service` 与 `harbordesk-syshelper`）：按 `/run/harbordesk-macvlan/routes` 维护 macvlan 宿主机互通。
- `homelab-docker-trusted`（`homelab-docker-host-fw.service`，受 `docker.allowBridgeHostAccess` 控制，默认 `true`）：动态允许所有 Docker 桥接网络容器（如 WireGuard/VPN 网关 `mirage`）访问 HarborDesk 实时管理端口、Samba（`445`）和宿主机网络容器端口。

## 版本与回退

Nixpkgs 跟踪 `nixos-26.11` 稳定分支，精确已验证提交锁定在 `nixos/flake.lock`。
日常更新通过 `nix flake update nixpkgs --flake path:./nixos` 更新锁文件；跨大版本升级时显式切换分支、构建并验证后再切换运行配置。
`system.stateVersion` 保持首次安装时的值，不随普通升级修改。

HarborDesk 源码已合并至本项目 `nixos/packages/harbordesk/src/`，由 Nix 从源码构建前端、主程序和 syshelper（见 `nixos/packages/harbordesk/SOURCE.md`）。
Nix 锁文件不会固定 HarborDesk 内管理的各应用容器镜像版本。
NixOS 系统回退不会恢复应用数据库或撤销数据迁移，仍需独立的数据备份。

## 验证状态

- 实机 `10.10.10.10`（`homeserver-prod`）已运行 `system-74-link`（HarborDesk `v1.3.6`），通过局域网访问、健康检查、27 个容器及 `mirage` WireGuard 桥接访问实测。
- 已在 VMware 中完成 Nix 求值、系统构建、断网离线 ISO 装机、外接存储、审计回归与挂载停止/恢复验证，见 [验证记录](VMWARE_VALIDATION.md)。
- `checks.x86_64-linux.storage` 已通过求值，尚未执行其中的自动化 QEMU 测试；物理拔盘与断电恢复演练仍建议在维护窗口按需执行。

参考：

- [NixOS 官方下载](https://nixos.org/download/)
- [NixOS 官方手册](https://nixos.org/manual/nixos/stable/)
- [NixOS 26.11 Samba 模块](https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/services/network-filesystems/samba.nix)
- HarborDesk 源码说明：`nixos/packages/harbordesk/SOURCE.md`（原外部项目历史来源 `D:\Gitea\HarborDesk`）
