# HarborDesk

面向 Linux NAS 的一体化纯 Go 单二进制桌面化工作台：在同一进程内合并了 **FileShelf**（文件管理 / 115 / SMB3 / FTS5 / WebDAV）与 **StackPier**（Docker Compose / 容器 / 镜像 / 数据卷 / 网络 / TTY / 定时任务），并通过可选的受限特权 Helper `harbordesk-syshelper` 接入宿主机 SMB、NetworkManager 与磁盘管理。

- **单一 Go 二进制 (`CGO_ENABLED=0`)**：双引擎通过进程内 `internal/{fileshelf,stackpier}` 直接运行；原 Linky 网关模块与自身 Docker 部署方式已移除。
- **桌面化外壳**：基于浮动窗口与侧栏导航的工作台界面，内置 QuickLook（含图片/视频/Markdown/DXF/VSDX）、CodeMirror 代码编辑器、本地宿主机终端、运维脚本与日志审计。
- **统一账号与配置库**：使用同一个 `harbordesk.db` 管理用户、挂载、权限与容器设置，只有一套工作台登录。[统一配置与迁移说明](docs/unified-workspace.md)
- **Linux 原生部署**：直接运行二进制，由 systemd 常驻管理；StackPier 使用宿主机的 Docker Engine、CLI 与 Compose。[原生部署指南](docs/linux-native.md)
- **宿主机特权隔离 (`harbordesk-syshelper`)**：主进程保持非特权运行，SMB / 网络 / 磁盘（ext4/xfs/mergerfs）操作经 Unix Socket 交给受限 Helper。[NixOS 集成说明](deploy/nixos/README.md)

## 实时工作台

完整入口与功能对照见 [功能对照清单](docs/feature-parity.md)。

- 文件空间按当前挂载卷和目录加载，支持多级面包屑、完整分页、收藏、最近访问与 FTS5 全局搜索。QuickLook 支持文本、Markdown、图片、视频、DXF/VSDX 预览与 CodeMirror 在线编辑。
- 上传与新建、跨卷复制和移动、打包下载、分享均接入进程内 FileShelf。`/s/<token>` 提供公开分享页，支持提取码、目录浏览、预览和下载权限。
- 容器与栈页直接使用 Docker 容器 ID，展示真实容器、多端口和所属应用栈；支持日志、详情、启停、更新、移除、Docker CLI 与 `docker run` 转 Compose。
- 容器控制台与本地宿主机终端均基于 xterm + WebSocket，支持缩放、Shell 选择、断开和重连，并复用统一管理员会话。
- 挂载设置包含 115 扫码、Cookie 验证、CID 目录选择和 SMB 连接测试。编辑时凭证留空保留原值；SMB 测试可使用已有挂载保存的密码。
- 设置页可配置 HTTP 管理端口，保存到统一配置库，点击“重启工作台”后进程内生效，应用容器继续运行。

## 快速本地运行

### 集成模式（默认，真实进程内双引擎）

```powershell
Set-Location web; npm.cmd run build; Set-Location ..
$env:PORT="8090"
go run ./cmd/harbordesk
```

本地开发显式使用 `8090`（与 Vite 开发代理一致），首次访问 `http://127.0.0.1:8090` 会进入首次启动向导创建管理员账号。正式部署默认使用 `80`；Linux systemd 服务已配置低位端口监听能力。

### 演示模式（无需 Docker 或 syshelper）

```powershell
$env:PORT="8090"; $env:HARBORDESK_DEMO="1"; go run ./cmd/harbordesk
```

## Debian / Linux 原生部署

构建并打包包含 `bin/`（`harbordesk` 与 `harbordesk-syshelper`）、`deploy/linux/` 与 `SHA256SUMS` 的安装包（支持 `amd64` 与 `arm64`）：

```sh
make package-amd64   # 或 make package-arm64
```

复制到 Linux 主机并执行一键安装：

```sh
sha256sum -c SHA256SUMS
sudo bash deploy/linux/install.sh
# 首次安装直接通过 NAS 的局域网地址访问：
sudo bash deploy/linux/install.sh --host 192.168.1.10 --port 80
# 显式校验二进制 SHA-256：
sudo bash deploy/linux/install.sh --checksum <64位hex>
# 尚未安装 Docker 的 Debian / Ubuntu，可由脚本安装官方 Engine、CLI、Compose：
sudo bash deploy/linux/install.sh --install-docker
```

脚本配置专用用户、Docker socket 访问、systemd 安全加固与开机启动，并验证服务用户的 Docker 与目录权限。重复运行会升级二进制与服务文件，采用同文件系统原子暂存并在健康检查通过后才更新 `.previous`；失败时自动回滚且保留已有 `.previous`、配置与数据。

完整说明见 [Linux 原生部署指南](docs/linux-native.md)，也可查看 [安装脚本](deploy/linux/install.sh)、[systemd 服务文件](deploy/linux/harbordesk.service)、[环境配置示例](deploy/linux/harbordesk.env.example) 与 [NixOS 模块](../../modules/harbordesk-syshelper.nix)。

## 常用环境变量

| 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `HOST` | `127.0.0.1` | Web 工作台监听地址 |
| `PORT` | `80` | 首次启动的 HTTP 工作台与 WebDAV (`/dav`) 端口；已有界面保存值时以配置库为准 |
| `HARBORDESK_DATA_DIR` | `./data` | 统一数据目录 |
| `HARBORDESK_STACKS_DIR` | `<dataDir>/stacks` | StackPier 托管的 Compose 应用栈目录 |
| `HARBORDESK_AUTO_MNT_DIR` | `/mnt` | FileShelf 自动扫描挂载目录 |
| `HARBORDESK_DEMO` | `0` | 显式启用内存演示模式 |
| `HARBORDESK_ADMIN_USER` / `HARBORDESK_ADMIN_PASS` | 空 | 可选：首次启动预设管理员账号 |
| `HARBORDESK_SYSHELPER_SOCKET` | `/run/harbordesk-syshelper/helper.sock` | 可选：`harbordesk-syshelper` Unix Socket 路径 |
| `HARBORDESK_HOST_IP` | 空 | 可选：StackPier 端口跳转使用的宿主机 IP |
| `HARBORDESK_COOKIE_SECURE` | `0` | 经 HTTPS 访问时建议设为 `1` |

## 进程内路由与权限边界

| 前缀 | 模块 | 权限 |
| --- | --- | --- |
| `/healthz`, `/readyz` | 健康与就绪探针 | 公开 |
| `/api/system/*`, `/api/auth/*`, `/api/public/*` | FileShelf | 公开 |
| `/api/mounts`, `/api/files*`, `/api/upload/*`, `/api/search*`, `/api/favorites*`, `/api/recent`, `/api/trash*`, `/api/tasks*`, `/api/shares*`, `/dav/*` | FileShelf | 已登录用户（按挂载卷授权） |
| `/api/admin/*` | FileShelf | 仅管理员 |
| `/api/harbordesk/settings/*`, `/api/harbordesk/restart`, `/api/harbordesk/hardware`, `/api/harbordesk/backups*`, `/api/harbordesk/scripts*`, `/api/harbordesk/logs`, `/api/harbordesk/audit*`, `/api/harbordesk/terminal/ws` | 工作台统一控制面 | 仅管理员 |
| `/api/host/{capabilities,smb*,network*,disks*}` | 宿主机管理 (`syshelper`) | 仅管理员 |
| `/api/docker/*`（兼容 `/api/stackpier/*`） | StackPier | 仅管理员（自动注入 `X-StackPier-Request: 1`） |

## 目录结构

```text
cmd/harbordesk/           Go 单二进制入口、--healthcheck、离线备份/恢复、优雅关闭
cmd/harbordesk-syshelper/ 受限特权宿主机 Helper 入口
internal/fileshelf/       内嵌 FileShelf 引擎（SQLite + FTS5 + 115 + SMB3 + WebDAV）
internal/stackpier/       内嵌 StackPier 引擎（Docker CLI / Compose / TTY / 定时任务）
internal/syshelper/       Unix Socket 协议与 Linux SMB / NetworkManager / 磁盘实现
internal/server/          统一路由、统一认证守卫、双引擎生命周期、终端、宿主机接口、演示存储
internal/workspace/       共享配置存储、旧数据库与配置迁移（兼容升级）
internal/webui/           go:embed 嵌入式前端静态资源
deploy/linux/             systemd 服务模板、环境示例与一键安装脚本
deploy/nixos/             NixOS harbordesk-syshelper 参考模块与文档
.gitea/workflows/         Gitea CI 检查与构建流水线
web/                      React 19 + TypeScript + Vite 6 + Tailwind v4 + Lucide
```

## 验证命令

```sh
make check          # vet + test + web-test + web-build + version-check
make ci             # fmt-check + tidy-check + vet + test-race + web-test + web-build + install-test + version-check
make package-amd64  # 构建并打包 linux/amd64（含 harbordesk-syshelper 与 SHA256SUMS）
make package-arm64  # 构建并打包 linux/arm64
```
