# 验证记录

按时间倒序归档 VMware 虚拟机、离线 ISO、外接存储、审计回归与生产部署的实测结果。

> [!NOTE]
> 早期记录中的 `/srv/storage/appdata/harbordesk` 为迁移前默认路径（现为 `/srv/storage/system/harbordesk`），`192.168.80.128` 为旧测试 VM IP（现为 `192.168.80.129`），`1fbe61b5b277` 为当时测试 ISO 的 Nixpkgs 提交（现跟踪 `nixos-26.11` 分支并由 `flake.lock` 锁定）。

## 总览

| 日期 | 提交 / 版本 | 环境 | 关键结果 |
| --- | --- | --- | --- |
| 2026-12-31 | 基线 `4a2f9fa` 后本地审计修复（HarborDesk `v1.6.2` 未提交） | 本地 + VMware 独立实例 | 全量审计修复与 4 项进化（保留 `allowRootPasswordLogin = true`）：Web 189/189、Go 22 包（含 Linux `media_ntfs_test.go` 与 `transcode_security_test.go`/`extract_security_test.go`）、`installer-target.sh`、`test-apply-release.sh`、`dockerPublishedFirewall` 7/7、全 NixOS 选项求值（含 `enableVAAPI` + `ups` + `snapraid` + `smartd.email`）、`harbordesk` Linux 离线构建与 `test-harbordesk-vm.sh` 独立实例冒烟全通过；尚未提交/推送/部署 |
| 2026-12-31 | HarborDesk `v1.5.7` | 本地 + VMware 独立实例 | 全量审计修复与进化：Web 175/175、Go 22 包、VMware `dockerPublishedFirewall` 7/7、`apply-release` 回滚测试、`lecoo-ec-hwmon`（Linux 6.18.70）内核编译、Nix 全配置求值与 `harbordesk` 离线构建及独立实例冒烟全通过；准备部署至 `10.10.10.10` |
| 2026-12-31 | HarborDesk `v1.5.6`（基线 `7bd7e89`） | 本地 + VMware 独立实例 | Nix 离线构建，172 项 Web 测试、22 个 Go 包、任务竞态检测、Restic 抽样恢复、隔离 SMB 解压、分片续传和发布回滚测试通过。未切换生产系统。 |
| 2026-12-30 | `9aa64ce` / `system-88-link` / HarborDesk `v1.5.1` | 生产 `10.10.10.10` + VMware | 新增懒加载客户端 `.docx` / `.xlsx` / `.pptx` 预览（`docx-preview`、`jszip`、`pptxtojson`；`?proxy=1` 读取、32 MiB 上限、`DOMPurify` 清洗，旧版 `.doc`/`.xls`/`.ppt` 除外）并补齐 `officePreview.test.mjs`；离线 ISO 仍为 `v1.3.6` / `da7b4a7` |
| 2026-12-30 | `c4d77fc` | 本地 + VMware | 完成 `v1.4.9` 全栈审计修复（Range 续传计数、收集上传空间守卫、`rows.Err()`、备份 WaitGroup、按序列号磁盘监控、NixOS 模块/CI/pre-commit 加固与 `track2AuditV149` 回归测试） |
| 2026-12-29 | `a87beda` / `system-86-link` / HarborDesk `v1.4.9` | 生产 `10.10.10.10` + VMware | 图表 `ResizeObserver` 回调 ref 修复、`NetworkView` 合并为 3 页签（接口与流量、路由与诊断、容器网络）、`InfraStatusCard` 精简为 3 卡片、`ResourceView` 5 页签与 SQLite 网络/磁盘 I/O 历史上线；离线 ISO 仍为 `v1.3.6` / `da7b4a7` |
| 2026-12-29 | `63f4ee9` | 本地 + 生产 | 图表坐标轴外置并裁剪前导空值；移除 `https-proxy.nix` 与内置 DDNS 客户端 |
| 2026-12-29 | `34cfd3a` | 本地 + 生产 | SQLite `system_metrics_history` 增加网络 Rx/Tx 与磁盘 I/O 历史采集、旧表迁移与计数器重置保护 |
| 2026-12-29 | `cf70356` 后本地审计修复 / HarborDesk `v1.4.4` | 本地 + VMware `192.168.80.129` | 12 项审计修复；真实 Rclone/Restic、缺盘/换盘、刷盘失败、WebDAV 撤销、代理、上传空间与 SnapRAID 告警回归通过；未提交、未部署生产、未重打 ISO |
| 2026-12-29 | `46cfece` / `system-81-link` | 生产 `10.10.10.10` + VMware | HarborDesk `v1.4.3` 上线（存储挂载迁入「文件空间 → 存储挂载」、工作台备份常驻「控制面板 → 更新与备份」、标签页精简；离线 ISO 仍为 `v1.3.6` / `da7b4a7`，待本批修复部署稳定后按需重打） |
| 2026-12-29 | `6d7a540` / HarborDesk `v1.4.2` | 生产 `10.10.10.10` + VMware | 拆分独立「数据备份」与「UPS 保护」桌面应用、「容器与栈」整合镜像仓库/维护/栈备份、v1.4.1 审计修复 |
| 2026-12-29 | `6e1ed87` / `system-79-link` | 生产 `10.10.10.10` + VMware | HarborDesk `v1.4.1` 上线（`/var/lib/harbordesk-alerts`、管理员 TOTP 重置 UI、Restic 快照浏览/校验、`options.nix` 优先级修复） |
| 2026-12-29 | `64dea9d` / `system-78-link` | 生产 `10.10.10.10` + VMware | HarborDesk `v1.4.0` 上线（全量审计修复：备份锁/回滚、WebDAV 应用密码、TOTP 恢复与速率限制） |
| 2026-12-29 | `89dee1a` / `system-77-link` | 生产 `10.10.10.10` + VMware | HarborDesk `v1.3.9` 上线（SnapRAID / Caddy HTTPS+DDNS 按需模块（`https-proxy.nix` 与内置 DDNS 已于 `63f4ee9` 移除）、任务中心异步备份、TOTP 2FA、22/22 Go 包 + 140/140 前端测试通过） |
| 2026-12-29 | `6af63f5` / `system-76-link` | 生产 `10.10.10.10` + VMware | Restic / Rclone / USB 一键备份与 NUT UPS 断电保护上线 |
| 2026-12-29 | `cd4929c` / `system-74-link` | 生产 `10.10.10.10` + VMware | `allowBridgeHostAccess = true` 覆盖全部 16 个 Docker 桥接网卡；`mirage` 访问 HTTP `80` 与 SMB2 `445` 实测通过 |
| 2026-12-28 | `da7b4a7` / HarborDesk `v1.3.6` | 生产 `10.10.10.10` + VMware | 12 项审计修复上线（`system-72-link`），离线 ISO 重新导出并校验 SHA-256（未执行新版 ISO 重装实测） |
| 2026-12-28 | 外接存储验收 | VMware（Linux `6.18.70`） | 模拟 USB/固定盘四分区、NTFS/exFAT/FAT/EXT/XFS/Btrfs、重复 UUID、SMB3 弹出拦截与异常断开全部通过 |
| 2026-12-27 | `882da9c` | VMware（断网） | 新版离线 ISO 断网装机全流程成功，默认端口 `80` 以非 root `CAP_NET_BIND_SERVICE` 启动 |
| 2026-12-22 | Dockge → HarborDesk | VMware | 完成双盘 XFS、多共享 Samba、`ssdData` 故障隔离与 HarborDesk 替换 Dockge 演练 |

---

## 2026-12-31 HarborDesk v1.5.6 审计回归

- 在 VMware 中核对 Go 依赖与 `vendorHash` 一致后离线构建。主机和安装镜像配置均通过求值，Docker 映射端口防火墙检查通过。未生成 ISO。
- 使用 `scripts/test-harbordesk-vm.sh` 启动仅监听回环地址的独立实例。首页、存活、就绪与版本检查通过。临时账号完成分片续传、错误长度重试、中文文件名上传与下载、ZIP 打包、取消、并发与限速设置以及任务历史核对。
- 隔离网络中的临时 Samba 共享验证了空目录打包、解压、同名改名和损坏文件清理。临时 Restic 仓库包含两个任务，抽检和恢复命中了指定任务的样本。115 代理使用模拟上游，未连接真实网盘。
- 从构建产物取回 PPTX Worker，在 Node 工作线程中解析生成的幻灯片并核对中文标题坐标。未做真实文档像素比对。
- `scripts/test-apply-release.sh` 使用临时 Git 仓库与模拟系统路径，验证发布锁、版本不匹配、失败回滚和后续发布保护。电源测试使用模拟命令。iOS 仅完成 Swift 语法解析，尚未使用 Xcode 或真机验证。

## 2026-12-29：v1.4.4 审计修复与 VMware 故障回归（基线 `cf70356`）

完成 12 项审计修复：备份保护目录的父路径拦截、任务运行前的挂载和磁盘身份核对、按任务解析 Restic `latest`、WebDAV 撤销后拒绝旧认证请求回填、受保护出站请求的代理边界、备份磁盘占用登记、USB 刷盘失败判定、上传合并峰值空间预检、保护概览自动刷新、SnapRAID 挂载告警恢复、稳定上传空间单测，以及共用路径解析和清除无效组件参数。另修复 SnapRAID 同秒告警文件覆盖，并在 HarborDesk 服务 PATH 中显式加入 `util-linux`，供 `findmnt` 使用。

| 检查 | 实测结果 |
| --- | --- |
| 本地回归 | `go test ./...` 的 22 个包、`go vet ./...`、前端 155 项测试、类型检查、前端构建和 `git diff --check` 通过 |
| VMware 构建 | 在 NixOS VMware 虚拟机离线构建 HarborDesk、Linux 回归测试程序和实际生成的 SnapRAID 服务脚本；最终 HarborDesk 包为 `/nix/store/1yjnq5pkwj44gvxq3azfdrfqzm121y94-harbordesk-1.4.4` |
| NixOS 配置 | `homeserver`、`homeserver-prod`、`installer` 的 `system.build.toplevel.drvPath` 求值通过；未执行系统切换或 ISO 构建 |
| Rclone / 磁盘身份 | 在三个临时 EXT4 loop 卷上真实复制和同步；卸载源卷、换成不同 UUID 卷后，任务均在执行命令前失败，目标原文件保留 |
| USB 刷盘 | 真实 Rclone 复制完成后注入 `sync -f` 失败；任务记录错误且不发送成功通知 |
| Restic 恢复 | 两个任务写入同一真实仓库；恢复 photos 的 `latest` 只得到 photos 文件，不恢复 documents 文件；单测另覆盖允许恢复到替换目标盘、拒绝替换仓库盘 |
| 认证 / 出站请求 | Linux 测试确认撤销后旧缓存发布失败；受限目标请求未发送到环境代理 |
| 上传空间 | 同卷双份空间及不足空间回归连续运行 20 次通过 |
| SnapRAID | 执行 Nix 实际生成脚本中的挂载检查和告警队列函数；缺盘后恢复使用同一去重键，同秒三条告警均保留；不执行真实 parity sync、不发送实际通知 |
| 隔离与清理 | `nixos/tests/audit-backup-vm.sh` 在 private mount namespace 内执行；只格式化测试工作目录下的三个 192 MiB sparse 文件，结束后确认临时挂载点和关联 loop 设备均已释放，原有 HarborDesk、Docker 仍为 active |

兼容行为：Linux 本地备份路径必须位于可识别的独立挂载卷，拒绝回落到根文件系统；旧任务在首次验证运行时记录卷身份，后续运行核对该身份。恢复目标允许使用替换磁盘，仓库身份仍需匹配。受保护的镜像仓库检查与通知 HTTP 客户端使用直连，不再继承 `HTTP_PROXY` / `HTTPS_PROXY`；Restic、Rclone 子进程的代理行为未改动。

复测入口：`bash nixos/tests/audit-backup-vm.sh WORK TEST_BIN_DIR SNAPRAID_SCRIPT`；仅用于可丢弃的 VMware 测试机，工作目录需匹配 `/srv/data-ssd/hd-audit-144.*`，并为 PATH 提供 Rclone、Restic 和 jq。ShellCheck 通过。

本轮未提交或推送代码、未部署 `10.10.10.10`、未重打离线 ISO。未覆盖真实云端仓库、物理 USB 热拔插、硬件断电或新 ISO 重装。

## 2026-12-29：生产发布与 Docker 桥接访问验证（`da7b4a7`、`cd4929c`）

- **`da7b4a7`（HarborDesk `v1.3.6`）**：通过 VMware（`192.168.80.129`）构建 `homeserver-prod`（`system-72-link`）并差量部署 26 个 store 路径至 `10.10.10.10`；导出并校验离线 ISO `nixos-homestead-installer-26.11-x86_64.iso`（`2020130816` 字节，SHA-256 `25d8099902a6f657ba8feef03d3b15ec14b1615a8635ef74145cbc43c0e465e7`）。
- **`cd4929c`（`allowBridgeHostAccess = true`）**：部署 `system-74-link`（仅重启 `homelab-docker-host-fw`，零停机）。实测 `homelab-docker-trusted` 加载全部 16 个桥接网卡（64 条规则）；从 `mirage` 访问 `http://10.10.10.10/healthz` 返回 `HTTP/1.0 200 OK`，`80`/`445`/`6680`/`19798`/`10.10.10.254:80` 均为 `OPEN`，SMB2 Negotiate 返回与本机 `127.0.0.1:445` 一致的 `fe 53 4d 42`；其他桥接容器（`waymark`、`gitea`）同样可访问 `80`/`445`。

## 2026-12-28：审计修复回归（基线 `da824b6`）

在 VMware NixOS 26.11 虚拟机中离线构建 HarborDesk 与防火墙服务，前端 138 项测试与 21 个 Go 包测试通过，`homeserver`、`homeserver-prod`、`installer` 求值通过。

| 场景 | 验证结果 |
| --- | --- |
| 安装器 | `bash nixos/tests/installer-target.sh`（临时文件与 loop 设备）：保护 UUID 命中、挂载中、探测失败及磁盘序列变化均被拒绝；通过 ShellCheck |
| 文件与脚本 | 隔离 Samba 共享实测首次上传成功、冲突返回 HTTP 409、重命名或覆盖可用；单测覆盖按字节进度、批量选择、取消复制重试、只读权限与删旧脚本后重启 |
| 工作台备份 | 助手离线时任务失败且不生成残缺备份；完整恢复拒绝缺项备份，同一目标目录可原地重试恢复 |
| 管理端口 | 临时服务切换前后 Windows 宿主机均可访问就绪接口；模拟同步暂停时拒绝切换、端口冲突时回退；发布检查拒绝进程不匹配的确认记录 |
| macvlan | 两种 `/32` 地址池均拒绝自动分配；手工 IP 可 ping 通；路由丢失且首次重建失败后下一轮恢复；删网后自动清理路由、虚拟网卡与配置 |

> 未覆盖物理热拔插、断电恢复及新版 ISO 启动重装。

## 2026-12-28：已有分区与 USB 外接存储验收

在 NixOS 26.11、Linux `6.18.70` 上使用 `dummy_hcd` + `g_mass_storage` 模拟 USB 设备、`scsi_debug` 模拟固定盘：

| 场景 | 验收结果 |
| --- | --- |
| 四分区 USB 盘 | NTFS、exFAT、FAT32、EXT4 只读保护与读写中文文件重挂均通过 |
| 固定盘与自动挂载 | 单设备 Btrfs、EXT2、EXT3、FAT16 读写/只读重挂通过；`-mount-all` 恢复 4 个已信任分区 |
| 整盘与只读格式 | 未分区 XFS 读写/只读通过；ISO9660 可读；HFS+、UDF 拒绝读写并支持只读 |
| 标识与占用保护 | 盘符变化后卷 ID 不变，过期弹出被拒，重复 UUID 不挂载；打开文件、绑定挂载及同连接其他盘均阻止弹出 |
| 共享与异常断开 | 离线返回 404，隔离 SMB3 连接期间阻止弹出、断开后放行；异常断开后退出列表并记录通知 |
| 初始化与回收站 | 换盘后旧初始化预览失效，空目录不能启动联合存储池；FAT32/exFAT/NTFS 外链收集与同名还原通过 |

> 未覆盖物理 USB 桥接芯片、真实 Windows 休眠盘及断网重装后重启全流程。

## 2026-12-27：离线 ISO 断网装机与默认端口 80（`882da9c`）

使用 `882da9c` 生成的 ISO（`2016165888` 字节，SHA-256 `46ffad8021684e560d2aec23246743b9a06a258deede0c91699c202240533999`），在 VMware 物理断开虚拟网卡完成断网装机：

- **修复项**：补齐 `iso.nix` 的构建期依赖（离线闭包缺失数为 `0`）；安装器改为先在 Live ISO store 执行 `nix build --offline` 再调用 `nixos-install --system`；`tty1` 启动标记改至 `/tmp/homelab-install-started-$UID`；统一输出镜像名 `nixos-homestead-installer-26.11-x86_64.iso`。
- **结果**：`sudo homelab-install --disk "$DISK" --iface ens160 --user admin --net-mode dhcp --confirm-wipe "$DISK"` 零在线回退成功，默认生成 `port = 80;`。重启后 `systemctl is-system-running` 为 `running`，`/srv/data-ssd` 自动挂载，缺目标主盘时依赖服务保持未启动；接入测试数据盘 UUID 后 `harbordesk` 以 UID `1000`、`CAP_NET_BIND_SERVICE`、`NoNewPrivs=1` 监听 `*:80`，Windows 宿主机访问返回 HTTP `200` 与健康状态 `ok`。

> 注：后续 `da824b6` 为支持内置 Web 终端 `sudo`/`su`，已将 `harbordesk.service` 的 `NoNewPrivileges` 调整为 `false`。

## 2026-12-22：基础安装、HarborDesk 替换 Dockge 与双盘 XFS 演练

早期在 `192.168.80.128`（2 vCPU / 3 GB 内存 / 40 GB 系统盘 + 4 GB 数据盘 + 2 GB 模拟 `data-ssd`）完成的基线验证摘要：

1. **基础安装与 NetworkManager 修复**：移除与 NetworkManager 冲突的 `networking.useDHCP` 显式设置，验证 UEFI 启动、按 UUID 挂载与缺盘停止服务（标记文件 SHA-256 `83b2577f...`、`4321:4321`、`0600` 全程不变）。
2. **HarborDesk 替换 Dockge**：验证自动停止移除 `docker-dockge.service`、`harbordesk --healthcheck`、未认证 API `401`、`docker`/`compose`/`buildx` 调用及卸载 `/srv/storage` 停止依赖服务。
3. **双盘 XFS + 多共享 Samba + `ssdData`（`HarborDesk v0.4.0`）**：
   - `sda`/`sdb` 盘符互换后仍按 UUID 准确挂载 `/srv/storage` 与 `/srv/data-ssd`。
   - `testparm -s` 确认仅导出 `[data]`、`[media]`、`[public]`（SMB3、`valid users = admin`）。
   - **副盘故障隔离**：卸载 `/srv/data-ssd` 时 `docker`/`harbordesk` 停止，`samba-smbd` 保持 `active`。
   - **主盘故障隔离**：卸载 `/srv/storage` 时全部依赖服务停止，重挂后自动恢复。
