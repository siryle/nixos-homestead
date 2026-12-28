# VMware 验证记录

> [!NOTE]
> 本文档按时间倒序记录验证历史。早先记录中的 `/srv/storage/appdata/harbordesk` 为迁移前的历史默认路径（当前默认已迁移至 `/srv/storage/system/harbordesk`），`192.168.80.128` 为旧测试 VM IP（当前为 `192.168.80.129`），`1fbe61b5b277` 为当时测试 ISO 的 Nixpkgs 提交（当前 `nixos/flake.nix` 跟踪 `nixos-26.11` 分支并由 `flake.lock` 锁定）。

## 2026-12-29 生产发布与 Docker 桥接访问验证（`da7b4a7`、`cd4929c`）

- **`da7b4a7`（HarborDesk `v1.3.6`）**：通过 VMware（`192.168.80.129`）构建 `homeserver-prod`（`system-72-link`）并差量部署 26 个 store 路径至 `10.10.10.10`；同步导出并校验离线 ISO `nixos-homestead-installer-26.11-x86_64.iso`（`2020130816` 字节，SHA-256 `25d8099902a6f657ba8feef03d3b15ec14b1615a8635ef74145cbc43c0e465e7`）。未对新 ISO 执行全新虚拟机重装实测。
- **`cd4929c`（`allowBridgeHostAccess = true`）**：构建并部署 `system-74-link` 至 `10.10.10.10`，仅重启 `homelab-docker-host-fw`（零停机）。实测 `homelab-docker-trusted` 自动加载全部 16 个 Docker 桥接网卡（64 条规则）；从 `mirage` 容器内访问 `http://10.10.10.10/healthz` 返回 `HTTP/1.0 200 OK`，`80`/`445`/`6680`/`19798`/`10.10.10.254:80` 均开放，SMB2 Negotiate 返回与本机 `127.0.0.1:445` 一致的响应头（`fe 53 4d 42`）；其他桥接容器（`waymark`、`gitea`）也可访问 `80`/`445`。

## 2026-12-28 审计修复回归

以 `da824b6` 为基线，在 VMware 的 NixOS 26.11 虚拟机中使用工作区源码和虚拟机自身的硬件、网卡设置。离线构建了 HarborDesk 和防火墙服务，前端 138 项测试和 Nix 包内的 21 个 Go 包测试通过。分别对 `homeserver`、`homeserver-prod` 和 `installer` 求值，未切换系统或重装虚拟机。

| 场景 | 验证结果 |
| --- | --- |
| 安装器 | 运行 `bash nixos/tests/installer-target.sh`，使用临时文件和 loop 设备。未挂载时通过，保护 UUID 命中、挂载中、模拟探测失败及磁盘序列变化均被拒绝。安装器和测试脚本通过 ShellCheck。 |
| 文件与脚本 | 隔离的 Samba 共享实测首次上传成功，冲突返回 HTTP 409，原会话可重命名或覆盖。自动化测试覆盖按字节计算进度、批量选择、取消复制后重试、只读目录权限和删除旧脚本后重启。 |
| 工作台备份 | NAS 模式下助手离线时任务失败且未生成备份，连接助手后成功。命令行完整恢复拒绝缺项备份，随后使用同一目标目录成功恢复数据库、存储、SMB 和 macvlan 配置。 |
| 管理端口 | 使用临时服务、独立数据目录和单独的防火墙链。Windows 宿主机通过虚拟网卡访问切换前后的就绪接口。模拟同步暂停时工作台拒绝切换，模拟重启时目标端口被占用则回退。发布检查拒绝与当前进程不匹配的防火墙确认记录。 |
| macvlan | 使用临时虚拟网卡和 Docker 网络。保留宿主机或网关地址的两种 /32 地址池均拒绝自动分配。手工指定 IP 后宿主机能 ping 通容器。删除路由并让首次重建失败后，下一轮同步恢复路由。通过 Docker 删除网络后，对应路由、虚拟网卡和助手配置均清除。 |

本轮使用模拟磁盘和虚拟网络，未执行物理热拔插、断电恢复或新版 ISO 启动安装。

## 2026-12-27：新版离线 ISO 断网装机与默认端口 80 全流程验证（`882da9c`）

使用提交 `882da9c` 生成的新版离线安装镜像 `nixos-homestead-installer-26.11-x86_64.iso`（`2016165888` 字节，SHA-256 `46ffad8021684e560d2aec23246743b9a06a258deede0c91699c202240533999`），在 VMware Workstation 测试虚拟机中**物理断开虚拟网卡**（`ethernet0.startConnected = "FALSE"`）完成全流程断网装机验证。

### 本轮修复的离线安装问题

1. **`nixos/installer/iso.nix` 缺少构建期依赖**：目标机重新生成 `hardware-configuration.nix` 与 `settings.nix` 时触发 `libcap-text-verifier`、`shellcheck-minimal`、`nukeReferences`、`kmod`、`kmod.dev`、`makeWrapper`、`dieHook`、`cpio`、`zstd`、`xz`、`findXMLCatalogs`、`nixos-install-tools` 及 `kernel.modules` 等构建依赖缺失，此前会级联尝试从 `stage0-posix` 重编源码。补齐至 `system.extraDependencies` 后，模拟差异化硬件与静态 IP 目标机的离线闭包缺失数为 `0`。
2. **`nixos/installer/homelab-install.sh` 两步离线安装**：`nixos-install --flake` 默认通过 `--store /mnt` 触发构建，未能复用 Live ISO 宿主 store 中已预置的构建期工具。改为先在 Live ISO 宿主 store 执行 `nix build --offline --no-link --print-out-paths`，再执行 `nixos-install --system "$offline_system"` 拷贝闭包并安装引导，实测零在线回退一次成功。
3. **`tty1` 自动启动与 ISO 命名**：将标记文件由 `/run/homelab-install-started` 改为 `/tmp/homelab-install-started-$UID`，消除自动登录 `nixos` 用户时的 `Permission denied` 提示；改用 `image.baseName = lib.mkForce "nixos-homestead-installer-26.11-x86_64"`，使构建直接输出 `nixos-homestead-installer-26.11-x86_64.iso`。

### 执行与结果

- 断网启动新版 ISO，`tty1` 无权限报错并自动启动安装向导；确认目标系统盘为 40 GiB 虚拟盘，两块数据盘（`11111111-2222-4333-8444-555555555555`、`22222222-3333-4444-8555-666666666666`）未触碰。
- 运行原生 `sudo homelab-install --disk "$DISK" --iface ens160 --user admin --net-mode dhcp --confirm-wipe "$DISK"`（未指定 `--web-port`），退出码 `0`，日志中未出现 `Offline install did not complete`，`settings.nix` 生成 `port = 80;`，`systemd-boot` 引导安装完成。
- 卸载 ISO 并重连网卡从系统盘启动（DHCP 获取 `192.168.80.129`），`systemctl is-system-running` 为 `running`，`/srv/data-ssd` 自动挂载且 `homelab-data-ssd-ready.service` 为 `active`，`ens160` 防火墙放行 TCP `80` 和 `445`。未挂载目标数据盘 `1b56c28a-...` 时，`homelab-storage-ready.service` 与 `harbordesk.service` 保持未启动，保护逻辑正常。
- 将测试数据盘 UUID `11111111-...` 接入 `settings.nix` 并切换后（将旧 `994:992` 目录移至 `/srv/storage/appdata/harbordesk.legacy-994` 备份以避免属主冲突），`harbordesk.service`、`harbordesk-syshelper.service`、`docker.service`、`homelab-storage-ready.service`、`homelab-data-ssd-ready.service` 均为 `active`。
- 运行中 `harbordesk` 进程 UID/GID 为 `1000`（`admin`），`CapEff`/`CapBnd`/`CapAmb` 均为 `0000000000000400`（仅 `CAP_NET_BIND_SERVICE`），`NoNewPrivs=1`，监听 `*:80`。
- 从 Windows 宿主机访问 `http://192.168.80.129/` 返回 HTTP `200`，`/healthz` 返回 `{"app":"harbordesk","mode":"integrated","status":"ok"}`，加载的 CSS 资源包含 `.settings-status-fan-row` 与 `4.6ch` 风扇转速右对齐样式。

## 2026-12-27：新部署默认管理端口 80

在既有 VMware Workstation 测试虚拟机 `192.168.80.128`（NixOS 26.11）中，使用独立空数据目录和临时 systemd 服务验证本次源码。测试没有分区、格式化磁盘或覆盖原有 HarborDesk 数据。

- 离线安装向导执行 `--dry-run`，未传入 `--web-port` 时生成 `port = 80;`，显式指定 `--web-port 18080` 时保留自定义值。
- 使用向导生成的设置及虚拟机硬件配置求值 NixOS：服务环境默认 `PORT=80`，普通用户 `admin`，`AmbientCapabilities` 和 `CapabilityBoundingSet` 均仅包含 `CAP_NET_BIND_SERVICE`，保留 `NoNewPrivileges=true`，可信接口防火墙放行 TCP `80`。
- 离线 ISO 的 `system.build.isoImage.drvPath` 求值通过。本次没有重新生成 ISO 文件，也没有执行断网装机测试。
- 空数据目录且未设置 `PORT` 环境变量的新实例，实际监听 `*:80`；进程 UID 为 `1000`，有效能力及环境能力仅为 `CAP_NET_BIND_SERVICE`，管理设置返回 `httpPort=80`、`runningPort=80`。
- 创建测试管理员后，API 保存 `18080` 并重启工作台成功；随后保存 `80` 并重启成功。再次执行 systemd 服务重启后，端口及登录会话保持正常。
- 从 Windows 宿主机访问 `http://192.168.80.128/` 返回 HTTP `200`，`/healthz` 和 `/readyz` 均通过。
- 测试服务、临时防火墙规则、临时安装模板链接和独立数据目录在验证后清理。

测试 Linux amd64 二进制 SHA-256：`3777c53e23e8f964d2e0db99e6cbfdfc3becfdf5ad1389f3567407a218e68e8e`。本地安装回归、Go 服务与管理端口回归、104 项前端测试、类型检查及前端构建均通过。既有实例已保存的非默认端口不会被新默认值覆盖。

> 注：下方主体记录包含最新的 **HarborDesk 原生部署验证** 以及此前 **Dockge 迁移前历史记录**。

## 环境

- VMware Workstation 25.0.0
- NixOS 26.11.3221.1fbe61b5b277 minimal x86_64 ISO
- UEFI，Secure Boot 关闭
- 2 vCPU，3GB 内存
- 40GB 系统虚拟磁盘，4GB 数据虚拟磁盘
- NAT 网络，测试地址为 `192.168.80.128`

测试虚拟机位于仓库外的 `D:\VMs\nixos-homelab-validation`，不会进入 Git。
测试使用独立的 SSH 密钥和虚拟磁盘；没有接触宿主机或其他虚拟机的数据。

## 执行的验证

1. 使用 NixOS Live ISO 启动 VMware 虚拟机。
2. 在 40GB 系统盘创建 GPT、EFI、swap 和 ext4 root 分区。
3. 在 4GB 数据盘创建 ext4 分区，UUID 为 `11111111-2222-4333-8444-555555555555`。
4. 在数据盘写入标记文件，记录 SHA-256、UID/GID 和权限：
   `83b2577f8e376d2c786f2829fb3f96003080d95659fd63e0029371a6a139fbe0`、`4321:4321`、`0600`。
5. 生成目标机硬件配置，运行 `nix flake lock`、`nix flake check --no-build` 和 `nixos-install`。
6. 启动安装后的系统，验证 DHCP、systemd-boot、SSH 和基础服务。
7. 填写测试数据盘 UUID、`ext4` 和 `ens160`，执行 `nixos-rebuild switch`，启用 Samba、Docker 和 Dockge。
8. 验证 Dockge 容器健康状态、端口绑定和数据目录映射。
9. 卸载数据盘，确认 `homelab-storage-ready`、Docker、Dockge 和 Samba 停止；重新挂载后恢复服务。
10. 重启虚拟机，再次确认服务自动恢复和数据文件不变。

## 结果

验证通过：

- `nix flake check --no-build` 通过，包含 `checks.x86_64-linux.storage` 的求值。
- 安装后的 `systemctl is-system-running` 为 `running`。
- DHCP 获取地址，系统重启后仍可通过 SSH 连接。
- `/srv/storage` 从数据盘 UUID 挂载，缺盘时不会被普通目录替代。
- Samba、Docker、Dockge 在启用数据盘后均为 `active`。
- Dockge `louislam/dockge:1.5.0` 容器为 `healthy`，只监听 `127.0.0.1:5001`。
- Dockge 的 `/app/data` 和 stacks 路径均绑定到 `/srv/storage`。
- 标记文件的内容、SHA-256、UID/GID 和 `0600` 权限在部署、卸载恢复和重启后均保持不变。
- 卸载数据盘时，Docker 引擎、Dockge、Samba 和存储校验服务均停止；重新挂载后均可恢复。

## 期间修复的问题

第一次安装发现基础模块显式设置 `networking.useDHCP = false`，但没有静态网络配置，安装后的系统没有网络。
改为依赖已启用的 NetworkManager 默认 DHCP 后，第二次安装成功。

第一次尝试直接设置 `networking.useDHCP = true` 又触发了 NetworkManager 模块的冲突断言。
最终配置删除该显式选项，只保留 `networking.networkmanager.enable = true`。

这些问题已修复在 `nixos/modules/base.nix`，不是测试环境的临时改动。

## 尚未验证

- 真实服务器硬件、真实网卡名、真实数据盘 UUID 和现有文件系统。
- Samba 客户端从 Windows 或其他 Linux 主机登录和读写文件。
- 真实应用 Compose 栈的迁移、备份和恢复。
- Docker 镜像摘要锁定；当前 Dockge 使用版本标签 `1.5.0`。
- 物理硬盘拔出、I/O 错误和文件系统损坏场景。

测试虚拟磁盘可以随时删除，不代表真实数据盘可以格式化或删除。

## HarborDesk 替换 Dockge 验证（2026-12-22）

在同一个 `NixOS Homelab Validation` 虚拟机（`192.168.80.128`）上，保留 `hardware-configuration.nix`、`vm-validation.nix`、数据盘配置和现有标记文件，同步移除 Dockge 后的仓库配置并执行验证。

### 执行的验证

1. `nix flake check path:./nixos --no-build`（覆盖 `nixosConfigurations.homeserver`、`packages.x86_64-linux.harbordesk` 和 `checks.x86_64-linux.storage`）。
2. `nix build --no-link --print-out-paths path:./nixos#harbordesk` 构建 HarborDesk 静态二进制包。
3. `nixos-rebuild switch --flake path:./nixos#homeserver`，确认自动停止/移除 `docker-dockge.service` 并启动 `harbordesk.service`。
4. 检查 `/healthz`、`/api/harbordesk/status`、前端 `/`、`harbordesk --healthcheck`、监听端口、防火墙规则和未认证 API 守卫。
5. 以 `harbordesk` 用户及 `docker` 附加组在 `harbordesk.service` 的实际 `PATH` 下验证 `docker version`、`docker compose version` 及 CLI 插件发现。
6. 卸载 `/srv/storage`，确认 `homelab-storage-ready`、`docker`、`harbordesk`、`samba-smbd` 全部停止且 `8090` 端口关闭；重新挂载并启动后恢复。
7. 重启虚拟机，确认所有服务自动恢复、`docker-dockge.service` 不再存在、标记文件不变。

### 结果

验证通过：

- `nix flake check --no-build` 与 `packages.x86_64-linux.harbordesk` 构建均通过。
- `nixos-rebuild switch` 自动停止了 `docker-dockge.service`，并启动 `harbordesk.service`；重启后 `docker-dockge.service` 不存在，`systemctl is-system-running` 为 `running`。
- `harbordesk.service` 以 `User=harbordesk`、`Group=harbordesk`、`SupplementaryGroups=docker` 运行，开启了 `PrivateTmp=yes`、`ProtectSystem=full`、`NoNewPrivileges=yes`、`UMask=0027`，并绑定 `homelab-storage-ready.service` 与 `docker.service`。
- 首次启动由 `harbordesk-prepare-dirs` 创建 `/srv/storage/appdata/harbordesk`（含 `mounts/`），`/healthz` 返回 `{"app":"harbordesk","mode":"integrated","status":"ok"}`，`fileshelf`、`stackpier`、`linky` 均报告 `healthy: true`、`mode: integrated`、`demo: false`。
- `harbordesk --healthcheck` 返回成功；前端 `/` 返回 `HTTP 200`；未认证访问 `/api/stackpier/state` 与 `/api/linky/config` 均返回 `HTTP 401`。
- 仅监听 `127.0.0.1:8090`（管理入口）和 `*:8443`（Linky 反代），`5001` 端口已消失；防火墙仅放行 TCP `22` 与 `ens160` 上的 TCP `445`，`8090`/`8443` 未对外放行。
- 在 `harbordesk.service` 的实际 `PATH` 中可直接使用 `docker` `29.10.1`、`docker compose` `5.7.1` 及 `buildx` `v0.38.1` 插件。
- 卸载 `/srv/storage` 时，`homelab-storage-ready`、`docker`、`harbordesk` 和 `samba-smbd` 均停止且 `8090` 关闭；重新挂载启动和整机重启后均可自动恢复，标记文件 `83b2577f8e376d2c786f2829fb3f96003080d95659fd63e0029371a6a139fbe0`、`4321:4321`、`0600` 保持不变。

### 发现的迁移注意事项

- 此前 Dockge 创建的 `/srv/storage/stacks` 属主为 `root:root`、权限为 `0700`。模块按设计未递归修改已有目录权限，因此 `harbordesk` 当前无权读写该目录。迁移旧环境时需按 [安装与运维说明](NIXOS_SETUP.md) 手动授权 `harbordesk` 读写 `/srv/storage/stacks`。

### 尚未验证

- 在浏览器中完成 HarborDesk 首次向导并实际部署/启停一个真实 Compose 栈（涉及给 `/srv/storage/stacks` 授权）。
- `checks.x86_64-linux.storage` 的自动化 QEMU 测试执行。
- 真实服务器硬件、Samba 客户端访问、115/SMB/ACME/DDNS 外部服务联动以及 `enableFFmpeg = true` 的视频缩略图提取。

## 双盘 XFS + 多共享 Samba + `ssdData` + HarborDesk v0.4.0 演练（2026-12-22）

在 `NixOS Homelab Validation`（`192.168.80.128`）上新增 2GB 虚拟盘 `data-ssd.vmdk`（模拟 512G 系统盘剩余 `p4`），并将原 4GB 数据盘重新格式化为 **XFS**（模拟 1.8T Unraid 盘，预置 `appdata/`、`backups/`、`data/`、`domains/`、`isos/`、`lxc/`、`media/`、`public/`、`system/` 空目录及探测文件），清空 Docker/Samba/HarborDesk 状态后全新部署验证。

### 结果

验证通过：

- 仓库 `settings.nix` 默认保持 `storage.enable = false`、`ssdData.enable = false`；虚拟机配置启用双盘 XFS 后，`nix flake check path:./nixos --no-build`（含 `harbordesk-0.4.0` 与 `checks.x86_64-linux.storage`）全部通过。
- 重启后 `sda`（4G XFS）与 `sdb`（40G 系统盘）设备名互换，按 UUID 挂载依然准确将 `11111111-...` 挂到 `/srv/storage`、`22222222-...` 挂到 `/srv/data-ssd`，全部 7 个单元均为 `active`，`systemctl is-system-running` 为 `running`。
- Docker `DockerRootDir` 为 `/srv/data-ssd/docker`（`0710 root:root`，`harbordesk` 无权读取）；`/srv/data-ssd/files`（`0750 harbordesk:harbordesk`）和 `/srv/storage/stacks`（`0750 harbordesk:harbordesk`）均可由 `harbordesk` 正常读写。
- 预置的 `/srv/storage/appdata/existing.txt`（`0:0:600`）及 `data/`、`media/`、`public/` 探测文件全部原样保留。
- `testparm -s` 确认 Samba 仅导出 `[data]`、`[media]`、`[public]`（无 `homelab`/`shares`/`appdata`/`backups`/`domains`/`isos`/`lxc`/`system`/`data-ssd`），均配置 `valid users = admin`、`server min protocol = SMB3`、`bind interfaces only = Yes`。
- **HarborDesk v0.4.0**（`/proc/1320/exe` SHA-256 `c39089183481dec3d66bd4b8eaab1ec972c67c2e1a9cad3558981d714ae80501`）启动干净无权限告警，`/healthz` 正常，`/api/system/info` 返回 `needsSetup: true`，三大引擎均为 `healthy: true`，`harbordesk --healthcheck` 通过；在其实际 `PATH` 下 `docker` `29.10.1`、`docker compose` `5.7.1` 均指向 `/srv/data-ssd/docker`。
- **副盘故障隔离测试**：卸载 `/srv/data-ssd` 后，`homelab-data-ssd-ready`、`docker`、`harbordesk` 全部停止且 `8090` 端口关闭，**`srv-storage.mount`、`homelab-storage-ready`、`samba-smbd` 保持 `active`**；重新挂载后全部恢复。
- **主盘故障隔离测试**：卸载 `/srv/storage` 后，`homelab-storage-ready`、`samba-smbd`、`docker`、`harbordesk` 全部停止；重新挂载后全部恢复且探测文件完整。
