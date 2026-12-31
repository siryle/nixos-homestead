# NixOS Homestead

基于 **NixOS 26.11** 的自托管家庭 NAS 项目：系统与服务配置全部纳入 Git 管理，应用数据独立保留在数据盘。

- **生产配置**位于 `nixos/hosts/homeserver-prod/`。部署成功后，发布脚本会输出提交、版本、当前及上一个系统路径。运行中的世代可用 `readlink /nix/var/nix/profiles/system` 核实。
- **管理工作台**使用 [HarborDesk 源码版本](nixos/packages/harbordesk/src/VERSION)，Linux 原生部署，内嵌 FileShelf、StackPier 和 syshelper。另有 [iOS 客户端](ios/README.md)。
- 新导出的离线 ISO 附带 `.sha256` 和 `.release` 清单。源码、已部署系统及离线镜像分别记录版本，升级其中一项不会改变其他两项。
- **目标硬件**：`x86_64`、16 GB 内存、UEFI，系统盘与数据盘物理隔离

## 核心能力

| 领域 | 当前方案 |
| --- | --- |
| 系统与基础服务 | NixOS 声明式管理启动、网络、SSH、防火墙、用户与定时维护（跟踪 `nixos-26.11`，由 `nixos/flake.lock` 锁定） |
| 数据盘与防误写 | 主盘 `/srv/storage`（1.8T XFS）与副盘 `/srv/data-ssd` 按 UUID 挂载并支持热插拔；缺盘时自动停止依赖服务，防止写入系统盘 |
| 文件共享（Samba） | 默认共享 `data`、`media`、`public`，强制 SMB3 + 加密 + 管理员认证；内置 Avahi / WSDD 局域网发现与 30 天 `vfs_recycle` 回收站 |
| 外接与已有分区 | 外接 USB 设备自动挂载并支持 NTFS 普通脏卷自动修复读写（休眠盘自动降级只读保护）；独立 **USB 拷贝** 应用提供镜像同步、单向更新、忽略规则与安全弹出 |
| 文件预览（Office & 音视频） | 懒加载客户端预览 `.docx`、`.xlsx`、`.pptx`（含 WMF/EMF 矢量转换、图表与 Worker 后台解析，上限 32 MiB，`DOMPurify` 清洗）；内置音频（含 `.ape`/`.cue`）与视频（含 `.flv`/`.avi`）按需转码缓存（2 GiB LRU 上限，可选 `homestead.harbordesk.enableVAAPI = true` 硬件编码） |
| 容器与工作台 | Docker 运行应用容器；HarborDesk 以普通管理员身份监听 `0.0.0.0:80`（持 `CAP_NET_BIND_SERVICE`），内置 Web 终端支持 `sudo`/`su`；应用栈与容器支持实时状态自动刷新 |
| 防火墙联动 | 自动管理同网桥发布端口、宿主机网络容器端口、macvlan 互通，以及全部 Docker 桥接容器访问宿主机 HTTP/SMB（`docker.allowBridgeHostAccess = true`） |
| 数据保护与 UPS | 独立桌面应用 **数据备份**（内置 **Restic** 加密版本快照、**Rclone** 云端同步、S3/SFTP/REST/WebDAV 可视化目标配置与 **USB 一键备份**，`data-backup.nix`，任务接入操作中心）与独立桌面应用 **UPS 保护**（**NUT UPS** 实时监控、告警与自动安全关机，`ups.nix`）；预置可选 **SnapRAID** 校验盘模块（`snapraid.nix`） |
| 账号安全与远程 | 支持 **TOTP 两步验证 + 一次性恢复码**；支持局域网管理端口配置、3 页签 **网络管理**（接口与流量、路由与诊断、容器网络）与容器网络诊断（`https-proxy.nix` 与内置 DDNS 已于 `63f4ee9` 移除） |
| 监控与历史曲线 | **资源监控**（5 页签：资源概览、进程管理、网络流量、磁盘性能、容器资源）支持 SQLite 持久化网络 Rx/Tx 与磁盘 I/O（吞吐/IOPS）历史曲线，安全与保护概览采用 3 卡片布局（数据备份、UPS 保护、SnapRAID） |
| 离线安装与恢复 | 定制离线 ISO（[校验文件](nixos-homestead-installer-26.11-x86_64.iso.sha256)，当前仍为 `v1.3.6` / `da7b4a7` 版本，待本批修复部署稳定后按需重打）开机自动拉起向导，支持纯离线装机、清盘前 `diskseq` 复核及 `--recover`（支持 XFS/ext4/Btrfs，支持 `--dry-run` 轻量预演）换盘恢复 |

> HarborDesk 自 `v1.1.9` 起已移除 Linky 反代与 `7999` 端口；`enableProxy` / `proxyPort` 配置项已不再生效。

## 常用入口

- **Web 工作台**：`http://10.10.10.10`
  - **文件空间 → 存储挂载**（原控制面板资源页已迁出）
  - **数据备份**（独立桌面应用，含 Restic / Rclone 可视化目标配置与 USB 一键备份）
  - **USB 拷贝**（独立桌面应用，含镜像同步 / 单向更新任务与安全弹出）
  - **UPS 保护**（独立桌面应用）
  - **网络管理**（3 页签：接口与流量、路由与诊断、容器网络）
  - **资源监控**（5 页签：资源概览、进程管理、网络流量、磁盘性能、容器资源；SQLite 持久化网络与磁盘 I/O 历史）
  - **容器与栈**（含镜像仓库、镜像维护、栈备份）
  - **控制面板 → 更新与备份 → 工作台备份与灾难恢复**（常驻卡片，含系统更新、回滚与旧世代清理）
- **一键发布脚本**（Windows，VMware 构建并差量部署）：
  ```powershell
  .\scripts\deploy-from-vm.ps1 -DryRun
  .\scripts\deploy-from-vm.ps1
  ```
- **启用版本自动递增钩子**（HarborDesk 功能代码提交时自动更新版本号）：
  ```bash
  git config core.hooksPath .githooks
  ```

### 数据保护与传输

- 在「数据备份」中可查看最近成功时间、下次计划及超期提示。Restic 任务支持手动验证，也可开启每周验证。验证会抽检 5% 仓库数据，从本任务快照前 500 项中选择一个不超过 32 MiB 的非空普通文件，在临时目录恢复并核验。完成后删除样本。仓库抽检、恢复验证和预演独立记录，均不计入正式备份成功率。
- 在「任务中心」中可调整后台队列并发和复制、移动、解压的单任务限速。设置在服务重启后恢复默认值。暂停会在下一个进度更新点生效，仍占用队列名额。当前服务进程内可重试失败批次的未完成项。上传请从原设备续传。

## 文档导航

| 文档 | 适用场景 |
| --- | --- |
| [系统架构与设计](docs/ARCHITECTURE.md) | 了解管理边界、数据目录、缺盘保护、权限模型与 Docker 防火墙设计 |
| [安装与部署指南](docs/INSTALL_GUIDE.md) | 使用离线 ISO 或手动方式装机、接入数据盘、换主板网卡回退与缺盘排查 |
| [升级、回滚与维护](docs/UPGRADE_AND_MAINTENANCE.md) | 日常升级、NixOS 分支升级、发布脚本、`nvd` 对比、回滚、GC 与 Git 接入 |
| [存储管理、日常功能与灾难恢复](docs/STORAGE_AND_RECOVERY.md) | 回收站/监控/外链等日常功能、USB/已有分区挂载、以及换系统盘离线恢复 |
| [验证记录](docs/VALIDATION_LOG.md) | VMware、离线 ISO、外接存储、审计回归与生产部署的实测记录归档 |
| [HarborDesk 源码说明](nixos/packages/harbordesk/SOURCE.md) | 源码导入来源、Nix 构建与离线单测、依赖哈希维护 |

## 目录结构

```text
.githooks/pre-commit           # 功能代码变更时自动递增 HarborDesk 版本号
docs/                          # 架构、安装、升级、存储恢复与验证文档
ios/                           # 原生 SwiftUI iOS 客户端（Xcode 工程与单测）
scripts/
  apply-release.sh             # 生产机远程发布、健康校验与自动回滚共享脚本
  deploy-from-vm.ps1           # Windows 一键构建与差量部署（VMware / 本地 / WSL）
  deploy-from-vm.sh            # Linux / macOS / WSL 一键构建与差量部署
  test-apply-release.sh        # 发布与自动回滚脚本回归测试
  test-harbordesk-vm.sh        # VMware 独立实例端到端冒烟测试
  test-ios.sh                  # macOS / iOS Simulator 自动测试脚本
nixos/
  flake.nix / flake.lock       # NixOS 26.11 flake 定义与锁文件
  hosts/
    homeserver/                # 通用模板（供离线 ISO 使用）
    homeserver-prod/           # 实机 10.10.10.10 生产配置
  modules/
    default.nix                # 共享模块导入入口（hosts 与 ISO 复用）
    options.nix                # homestead.* 选项定义与 schema 校验
    base.nix                   # 主机名、网络、用户、SSH、基础包
    net-fallback.nix           # 换主板网卡改名时的单线安全回退
    storage.nix                # UUID 挂载、udev 热插拔与就绪检查
    samba.nix                  # Samba SMB3、Avahi/WSDD 与回收站清理
    containers.nix             # Docker 服务与 host/macvlan/桥接防火墙
    docker-published-firewall.{nix,py}
    harbordesk.nix             # HarborDesk 服务与灾难恢复首启自检
    harbordesk-syshelper.nix   # 特权助手与升级/回滚/GC/电源包装脚本
    data-backup.nix            # Restic / Rclone 工具链（默认开启）
    ups.nix                    # NUT UPS 监控、共享告警队列与自动关机
    snapraid.nix               # 可选 SnapRAID 校验保护（默认关闭）
    lecoo-ec-hwmon.{nix,c}     # 可选 Lecoo MINI PRO-AHP 风扇 RPM 模块
    maintenance.nix            # GC、optimise、journald、fstrim、smartd 与单元告警
  packages/harbordesk/
    default.nix                # 从源码构建前端、Go 程序与离线单测
    SOURCE.md                  # 源码维护说明
    src/                       # HarborDesk 后端、前端、测试及锁文件
  installer/
    iso.nix                    # 定制离线安装 ISO
    homelab-install.sh         # 自动分区、灾难恢复与交互装机向导
  tests/
    storage.nix                # 挂载依赖 QEMU 测试
    media.nix / media-vm.sh    # 已有分区与外接 USB 回归测试
    installer-target.sh        # 安装器目标盘安全保护测试
    docker-published-firewall.py
```

## 快速检查

在具备 Nix 与虚拟化支持的 `x86_64-linux` 主机上运行：

```bash
nix --extra-experimental-features 'nix-command flakes' flake lock path:./nixos
nix --extra-experimental-features 'nix-command flakes' build --no-link path:./nixos#checks.x86_64-linux.storage
```

> 以上测试仅格式化其创建的临时虚拟机磁盘，不接触宿主机数据盘。
