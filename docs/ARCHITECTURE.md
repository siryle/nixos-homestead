# 系统架构与设计

本文说明 `nixos-homestead` 的核心边界、目录结构、存储保护、权限模型和防火墙设计。安装步骤见 [安装与部署指南](INSTALL_GUIDE.md)，日常升级见 [升级、回滚与维护](UPGRADE_AND_MAINTENANCE.md)。

## 1. 硬件与管理边界

- **目标规格**：`x86_64`、16 GB 内存、UEFI；系统盘与数据盘物理隔离（重装系统盘不触碰数据盘）。
- **生产实例**：`10.10.10.10` 由 `nixos/hosts/homeserver-prod/` 管理（已填入真实分区 UUID、`eno1` 静态地址、`harbordesk.flakeAttr = "homeserver-prod"`）。
- **通用模板**：`nixos/hosts/homeserver/` 中的未知硬件字段保持为空，专供离线 ISO 按目标机现场生成。
- **合并存储**：暂不启用 mergerfs，保留现有 XFS 分区原样。

| 职责 | 管理方式 |
| --- | --- |
| 启动、网络、SSH、用户、防火墙 | NixOS 原生模块 |
| 数据盘挂载与校验 | 主盘 `/srv/storage`（1.8T XFS）与可选副盘 `/srv/data-ssd`（系统盘剩余 `p4`）均按真实分区 UUID 挂载 |
| Samba 文件共享 | NixOS 原生服务，共享主盘 `data/`、`media/`、`public/`（不共享 `ssdData`） |
| Docker 引擎 | NixOS 模块（`nixos/modules/containers.nix`） |
| HarborDesk 原生服务 | 自定义源码包 + systemd 模块（`packages/harbordesk`、`modules/harbordesk.nix`），不通过 Docker 部署 |
| 应用 Compose 栈 | 由 HarborDesk 内嵌的 StackPier 统一管理，每个栈保持唯一配置来源 |
| 账号与凭据 | 在目标机交互设置，不以明文写入 Git 或 `/nix/store` |

> 本项目不部署 Dockge、1Panel 或 mdserver-web；修改应用栈时请直接以 Compose 文件为准，避免维护两份配置。

## 2. 两阶段启用原则

1. **第一阶段（基础系统）**：保持 `storage.enable = false`，只安装 NixOS、SSH 与基础网络；此时 Samba、Docker 和 HarborDesk 均不启动。
2. **第二阶段（接入数据盘）**：核实目标分区 UUID、文件系统类型、原有文件 UID/GID 和局域网网卡后，再开启 `storage.enable = true`（以及可选的 `ssdData.enable = true`）。

存储模块支持 `ext4`、`xfs` 和 `btrfs`；遇到其他文件系统时不自动格式化转换。模板中不提供无确认的整盘清空脚本。

## 3. 缺盘保护与故障隔离

数据盘按 **文件系统 UUID** 挂载，并使用 `nofail` 允许缺盘时仍能进入系统排障；依赖数据的服务通过 systemd 强绑定保护：

| 服务 | 依赖校验 | 效果 |
| --- | --- | --- |
| `samba-smbd` | `homelab-storage-ready.service` | 副盘故障不影响主盘 SMB 共享 |
| `docker` | 主盘 +（启用 `ssdData` 时的）`homelab-data-ssd-ready.service` | 任意所需盘缺失或卸载时停止 Docker（已关闭 `live-restore`） |
| `harbordesk` | `docker.service` + 所需存储校验服务 | 缺盘时不向系统盘空目录写入数据库或上传文件 |

> 这些依赖可防止缺盘误写，但不能替代硬盘故障或误删的数据备份。

## 4. 数据目录布局

```text
/srv/storage/                 # 主数据盘（1.8T XFS，保留已有目录）
  data/                       # Samba 共享 data
  media/                      # Samba 共享 media
  public/                     # Samba 共享 public（仍需管理员登录）
  system/harbordesk/          # HarborDesk 默认数据目录（harbordesk.db、配置、证书、备份）
    mounts/                   # FileShelf 自动扫描目录（默认为空）
    runtime/alert-queue/      # 旧版告警队列（后端兼容读取）
    syshelper/                # 特权助手状态、nixos-job.{json,log} 与托管 smb.conf
  stacks/                     # StackPier 管理的应用 Compose 栈
  appdata/                    # 保留不动（旧版数据目录若在此处需手动迁移或用 harbordesk.dataDir 固定）
  backups/ domains/ isos/ lxc/# 保持不动，不经 Samba 共享

/srv/data-ssd/                # 可选副盘（512G 系统盘剩余 p4，不共享 SMB，不设 nosuid）
  docker/                     # Docker data-root（启用 ssdData 时）
  files/                      # 仅供 HarborDesk FileShelf 按需挂载
```

- **默认挂载**：HarborDesk 默认挂载整块主盘 `storage:/srv/storage:rw`（无需预建 `data`/`media`/`public` 子目录），可通过 `harbordesk.defaultMounts` 覆盖。
- **自动排除**：FileShelf 搜索索引会自动跳过 `appdata`、`system`、`cache`、`backups`、`lost+found`、`@eaDir`、`$RECYCLE.BIN`、`syshelper` 和 `harbordesk.dataDir`；Samba 同样禁止导出 `system/` 与 HarborDesk 数据目录。
- **共享告警队列**：所有宿主机告警生产者（`smartd`、systemd `OnFailure`、UPS `nutmon`、SnapRAID、NixOS 升级脚本）统一写入 `/var/lib/harbordesk-alerts`（`2770 admin:harbordesk-alert`），脱离 `0770` 的 HarborDesk 数据目录；HarborDesk 同时兼容读取 `/srv/storage/system/harbordesk-alerts` 与旧路径 `runtime/alert-queue/`。
- **权限策略**：服务仅创建缺失的必要目录，不对整块数据盘递归执行 `chown` / `chmod`。

## 5. 管理入口与权限模型

| 入口 | 端口 / 范围 | 关键安全与行为说明 |
| --- | --- | --- |
| SSH | TCP `22` | 普通用户按 `admin.allowPasswordAuth` 控制密码登录；`root` 密码登录默认关闭（`prohibit-password`），仅 `admin.allowRootPasswordLogin = true` 时开启（`homeserver-prod` 已开启）；配置了受信任局域网接口时仅在局域网接口放行（含 `net-fallback` 回退口），阻断 Docker 网桥访问宿主机 SSH |
| Samba | TCP `445`（及发现端口） | 仅监听 `lo` 与 `samba.trustedInterfaces`；强制 SMB3 + 加密 + 管理员登录（无匿名共享）；默认启用 `Avahi`（UDP `5353`）、`samba-wsdd`（UDP `3702` / TCP `5357`）与 30 天 `vfs_recycle` 回收站 |
| HarborDesk | 默认 `0.0.0.0:80` | 仅在 `samba.trustedInterfaces` 放行（`v1.1.9` 起已移除 Linky 和 `7999` 端口；`https-proxy.nix` 与内置 DDNS 已于 `63f4ee9` 移除）；以 `admin.name` 运行（附加组 `docker`、`UMask = 0007`），持 `CAP_NET_BIND_SERVICE` 绑定 `80` 端口；仅在非回环地址且 `openFirewall = true` 时发布 Avahi HTTP 服务 |

> **内置 Web 终端说明**：`harbordesk.service` 设置了 `NoNewPrivileges = false`，并移除了 `CapabilityBoundingSet`、`ProtectSystem` 与 `ProtectHome` 限制，以便管理员在网页终端内执行 `sudo -i` / `su`。主进程仍以普通用户运行并只向可信管理员开放账号。

## 6. Docker 与宿主机防火墙设计

为避免容器访问宿主机或跨网络流量被默认规则误拦，防火墙由四条独立链自动维护（每 5 秒同步，防火墙重载后自动恢复）：

| iptables 链 | 维护服务 / 开关 | 作用 |
| --- | --- | --- |
| `homelab-docker-pub` | `homelab-docker-published-fw` | 允许同网桥容器通过宿主机 IP 访问已发布端口（跳过仅绑回环的端口） |
| `homelab-docker-host` | `homelab-docker-host-fw` / `docker.autoAllowHostNetwork`（默认 `true`） | 在受信任局域网网卡上自动放行 `network_mode: host` 容器监听端口及 HarborDesk 实时管理端口 |
| `homelab-macvlan-host` | `homelab-docker-host-fw` + `harbordesk-syshelper` | 按 `/run/harbordesk-macvlan/routes` 维护 macvlan 宿主机互通 shim 网卡的访问规则 |
| `homelab-docker-trusted` | `homelab-docker-host-fw` / `docker.allowBridgeHostAccess`（默认 `true`） | 动态解析全部 Docker 桥接网卡（`docker0`、`br-*` 与自定义桥接名），放行桥接容器访问 HarborDesk、Samba（`445`）和宿主机网络端口（使 WireGuard/VPN 网关容器如 `mirage` 可直接访问 `http://10.10.10.10` 与 `\\10.10.10.10`） |

> 如需将 Docker 桥接容器与宿主机服务严格隔离，在 `settings.nix` 中设置 `docker.allowBridgeHostAccess = false;` 即可。

## 7. 工作台视图与监控指标

- **网络管理（`NetworkView`）**：精简为 3 个页签（**接口与流量**、**路由与诊断**、**容器网络**）；内置 Caddy 反代配置与 DDNS 客户端已于 `63f4ee9` 移除。
- **安全与保护概览（`InfraStatusCard`）**：精简为 3 张状态卡片（**数据备份**、**UPS 保护**、**SnapRAID**），按单任务维度汇总超期、校验与凭据状态。
- **资源监控（`ResourceView`）**：提供 5 个页签（**资源概览**、**进程管理**、**网络流量**、**磁盘性能**、**容器资源**）；后端从 `/proc/net/dev` 与 `/proc/diskstats` 采集物理网卡吞吐与整盘读写速率/IOPS，并在 SQLite `system_metrics_history` 表中持久化（支持旧表自动迁移与计数器重置保护），图表坐标轴外置并自动裁剪前导空值。
- **文档快速预览（`QuickLookModal`）**：懒加载客户端预览组件（`DocxPreview`、`XlsxPreview`、`PptxPreview`），依赖 `docx-preview`、`jszip`、`pptxtojson` 与按需加载的 `emf-converter/lite`；经 `?proxy=1` 读取（32 MiB 上限），`.docx` 经清洗后在 `sandbox` `<iframe>` 内隔离渲染，`.pptx` 在 Web Worker 中解析并支持图表与 WMF/EMF 转换，不包含旧版二进制 `.doc` / `.xls` / `.ppt` 预览。

## 8. 版本与验证现状

- **系统分支**：跟踪 `github:NixOS/nixpkgs/nixos-26.11`，精确提交锁定在 `nixos/flake.lock`；`system.stateVersion` 保持首次安装值（`"26.11"`），不随普通升级改动。
- **应用源码**：HarborDesk 源码直接位于 `nixos/packages/harbordesk/src/`（当前版本见 [VERSION](../nixos/packages/harbordesk/src/VERSION)），随 Nix 构建（当 `nixpkgs` 自带 Go 低于 `1.27.5` 时条件覆盖至 `1.27.5`，详见 [SOURCE.md](../nixos/packages/harbordesk/SOURCE.md)）。
- **验证状态**：实机 `10.10.10.10` 与 VMware 回归均已记录在 [验证记录](VALIDATION_LOG.md)；离线 ISO 当前仍为 `v1.3.6`（`da7b4a7`），已补齐 AMD 微码与静态网络闭环，待本批修复部署稳定后按需重打；`checks.x86_64-linux.storage` 已通过求值，自动化 QEMU 执行待按需运行。

参考：[NixOS 官方下载](https://nixos.org/download/) · [NixOS 官方手册](https://nixos.org/manual/nixos/stable/) · [NixOS 26.11 Samba 模块](https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/services/network-filesystems/samba.nix)
