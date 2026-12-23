# VMware 验证记录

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
