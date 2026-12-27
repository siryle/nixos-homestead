# Linux 原生部署（双引擎 + 可选特权 Helper）

HarborDesk 以纯 Go 单二进制（`CGO_ENABLED=0`）直接运行在 Linux 上，在同一进程内启动 **FileShelf** 与 **StackPier** 两个引擎，并提供桌面窗口化工作台。原 Linky 网关模块及 HarborDesk 自身的 Docker 部署方式已移除。

运行关系：systemd 启动非特权的 `harbordesk` 进程；内嵌 StackPier 通过宿主机 Docker Engine、Docker CLI 与 Compose v2 管理应用容器。如需在网页端管理宿主机 SMB、NetworkManager 和磁盘（ext4/xfs/mergerfs），可额外运行受限的 `harbordesk-syshelper`（参考 [deploy/nixos/](../deploy/nixos/README.md)）。

用户、权限、挂载与容器配置统一存入数据目录根部的 `harbordesk.db`，共用一套账号与工作台入口。从旧版本升级时，历史目录会自动归档至 `legacy/`（兼容升级），详见 [统一配置与迁移说明](unified-workspace.md)。

## 一键安装（推荐）

将发布包解压到主机后，在包含 `bin/`、`deploy/` 与 `SHA256SUMS` 的目录执行：

```sh
mkdir -p harbordesk
tar -xzf harbordesk-linux-amd64.tar.gz -C harbordesk
cd harbordesk
sha256sum -c SHA256SUMS
sudo bash deploy/linux/install.sh
```

`Makefile` 提供 `package-amd64` 与 `package-arm64` 目标，打包内容包含 `harbordesk`、`harbordesk-syshelper`、`deploy/linux/` 与 `SHA256SUMS`。安装脚本自动识别 `x86_64` / `aarch64`，并支持通过 `--checksum <sha256>` 在安装前校验二进制摘要。

脚本需要 Linux、正在运行的 systemd 和 CA 根证书。它创建专用运行用户及所需目录、配置 Docker 附加组、安装环境配置与 systemd 服务、设置开机启动并检查健康状态。FileShelf 与 StackPier 在同一个进程内启用。

首次安装时可设置监听地址和端口，或显式校验二进制：

```sh
sudo bash deploy/linux/install.sh --host 192.168.1.10 --port 80
# 指定其他位置的二进制并校验 SHA-256：
sudo bash deploy/linux/install.sh --binary /tmp/harbordesk-linux-amd64 --checksum <64位hex>
```

默认检查已有 Docker，不替换它。未安装 Docker 的 Debian / Ubuntu 可加上 `--install-docker`，脚本会从 Docker 官方软件源安装 Engine、CLI、Compose 插件；若中途失败，会自动清理本次新建的 apt 源与 keyring 文件：

```sh
sudo bash deploy/linux/install.sh --install-docker
```

已有 Docker 安装缺少 CLI、Compose 或权限时，脚本会给出错误并要求修复对应安装，不自动卸载或替换现有 Docker/containerd。普通安装不会重启已运行的 Docker；停止状态的 Docker 服务会被启动。安装前还会以 HarborDesk 的实际运行身份和环境检查 Docker 连接及数据、栈目录的读写权限，避免 root 命令成功而工作台无权访问。

已有 NAS 目录不会被递归更改所有者。若 `/opt/stacks` 已存在但专用用户没有权限，请按下文目录权限说明授予权限，或在 `/etc/harbordesk/harbordesk.env` 中设置其他栈目录后重新运行。

重复执行相同命令即可升级；原环境配置及数据保留，`--host` / `--port` 不会覆盖已有配置。备份文件先暂存在与目标相同的目录中以确保原子同文件系统重命名，**仅在新服务通过健康检查后**才将旧二进制/unit 提升为 `.previous`。新服务启动或健康检查失败时自动恢复原二进制、unit 和运行状态，同时不覆盖已有的 `.previous`；此回滚不撤销数据库迁移，升级前仍应备份实例数据。

以下保留手动安装步骤与运维说明。

## 1. 准备运行依赖

宿主机需要 Docker Engine、Docker CLI、Compose v2、CA 根证书；视频缩略图功能可选安装 ffmpeg。无需在运行机安装 Go、Node.js、Nginx 或独立数据库。

已有 Docker 的主机先验证，避免重复安装或改变已有容器环境：

```sh
sudo docker version
docker compose version
sudo systemctl status docker --no-pager
```

尚未安装的 Debian 主机按 [Docker 官方 Debian 安装说明](https://docs.docker.com/engine/install/debian/) 配置软件源并安装 Engine、CLI 与 Compose 插件，不要仅安装命令行客户端。

## 2. 准备可执行文件

运行 `uname -m`：`x86_64` 使用 `bin/harbordesk-linux-amd64`；`aarch64` 使用 `bin/harbordesk-linux-arm64`。将匹配架构的文件与 `deploy/linux/` 模板复制到目标机。下面安装示例以 amd64 为例。

从源码构建时，在构建机执行（Go 版本需满足 `go.mod`）：

```sh
make build-amd64   # 或 make build-arm64
# 完整发布包（含 harbordesk-syshelper、deploy/linux/、SHA256SUMS）：
make package-amd64 # 或 make package-arm64
```

## 3. 安装 systemd 服务

在包含 `bin/` 和 `deploy/` 的目录执行。服务使用专用用户，借助 `docker` 组访问 rootful Docker 的本地 socket。该组拥有管理宿主机的高权限，因此管理页面账号应仅提供给可信管理员。

```sh
sudo apt-get update
sudo apt-get install -y ca-certificates
# 可选：需要视频缩略图时安装
# sudo apt-get install -y ffmpeg

if ! getent passwd harbordesk >/dev/null; then
  sudo useradd --system --user-group --home-dir /var/lib/harbordesk --no-create-home --shell /usr/sbin/nologin harbordesk
fi
getent group docker
sudo install -d -o root -g root -m 0750 /etc/harbordesk
sudo install -d -o harbordesk -g harbordesk -m 0750 /var/lib/harbordesk
sudo install -d -o harbordesk -g harbordesk -m 0750 /var/lib/harbordesk/mounts
sudo install -o root -g root -m 0755 ./bin/harbordesk-linux-amd64 /usr/local/bin/harbordesk
sudo install -o root -g root -m 0644 ./deploy/linux/harbordesk.service /etc/systemd/system/harbordesk.service
# 仅首次安装复制环境文件，升级时保留原文件。
sudo test -e /etc/harbordesk/harbordesk.env || sudo install -o root -g root -m 0600 ./deploy/linux/harbordesk.env.example /etc/harbordesk/harbordesk.env
```

模板的栈目录是 `/opt/stacks`。如果目录尚不存在，创建并授予服务用户权限：

```sh
if ! sudo test -e /opt/stacks; then
  sudo install -d -o harbordesk -g harbordesk -m 0750 /opt/stacks
fi
```

如果目录已有应用栈，不要直接递归更改文件所有者。通过现有管理组或 ACL 允许 `harbordesk` 读写需要托管的栈目录，或在环境文件里改用已经授权的目录。目录中的 Compose、`.env` 及元数据也需具备相应权限。

服务模板已配置 `SupplementaryGroups=docker`，并启用了 `NoNewPrivileges=true`、`PrivateTmp=true`、`ProtectSystem=full`、`ProtectHome=true`、`ProtectHostname=true`、`ProtectClock=true`、`RestrictNamespaces=true`、`CapabilityBoundingSet=CAP_NET_BIND_SERVICE`、`AmbientCapabilities=CAP_NET_BIND_SERVICE`、`RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK`、`SystemCallArchitectures=native` 等安全加固选项（因本地终端 PTY 需要 `/dev/ptmx` 与 `/dev/pts/*`，未启用 `PrivateDevices=true`；`AF_NETLINK` 用于 Go `net.Interfaces()`）。仅授予低位端口监听能力，可使用 `80` 等低于 `1024` 的 HTTP 端口；服务仍以非 root 用户运行。修改管理端口时，还需在宿主机防火墙同步放行新端口。

启动服务前可验证相同身份能连接 Docker：

```sh
sudo -u harbordesk -g docker env DOCKER_HOST=unix:///var/run/docker.sock docker version
sudo -u harbordesk -g docker docker compose version
sudo systemctl daemon-reload
sudo systemctl enable --now harbordesk
sudo systemctl status harbordesk --no-pager
```

## 4. 首次访问与配置

环境文件默认监听 `127.0.0.1:80`。远程首次配置可从电脑建立 SSH 隧道（本地使用不需要特权的 `8090`）：

```sh
ssh -N -L 8090:127.0.0.1:80 用户@NAS地址
```

访问电脑上的 `http://127.0.0.1:8090` 创建管理员。也可在 `/etc/harbordesk/harbordesk.env` 中取消注释 `HARBORDESK_ADMIN_USER` / `HARBORDESK_ADMIN_PASS` 预设首次管理员账号。局域网直接访问时，用 `sudoedit /etc/harbordesk/harbordesk.env` 将 `HOST` 设置为 NAS 的具体局域网 IP，再执行 `sudo systemctl restart harbordesk`。

如需接入特权宿主机管理（SMB / NetworkManager / 磁盘），可部署 `harbordesk-syshelper` 并在环境文件中配置 `HARBORDESK_SYSHELPER_SOCKET=/run/harbordesk-syshelper/helper.sock`。NixOS 主机可直接使用正式模块 [nixos/modules/harbordesk-syshelper.nix](../../../modules/harbordesk-syshelper.nix)。

主要路径：

| 内容 | 默认路径 |
| --- | --- |
| 可执行文件 | `/usr/local/bin/harbordesk` |
| 可选特权 Helper | `/usr/local/bin/harbordesk-syshelper`（或 NixOS Derivation） |
| systemd 服务 | `/etc/systemd/system/harbordesk.service` |
| 环境配置 | `/etc/harbordesk/harbordesk.env` |
| 统一账号、挂载与容器配置库 | `/var/lib/harbordesk/harbordesk.db` |
| 统一会话与挂载凭据密钥 | `/var/lib/harbordesk/secret.key` |
| SQLite、密钥、挂载凭证、任务和备份 | `/var/lib/harbordesk` |
| 应用栈 Compose 与 `.env` | `/opt/stacks` |

本地文件挂载直接填写主机绝对路径，例如 `/srv/nas/media`，无需 Docker 卷映射。应通过 Linux 文件权限授予服务用户访问权；应用中的 `rw` 设置不会越过操作系统权限。不要将 NAS 业务文件放入 `/tmp` 或 `/home`（若确需挂载 `/home` 下路径，请用 `sudo systemctl edit harbordesk` 覆盖 `ProtectHome=false`）。

若 NAS 目录依赖外部磁盘或网络文件系统，可用 `sudo systemctl edit harbordesk` 添加 `[Unit]` 段的 `RequiresMountsFor=/srv/nas/media`，确保先挂载再启动。

## 5. 运维与检查

```sh
sudo journalctl -u harbordesk -f
curl --fail http://127.0.0.1:80/healthz
curl --fail http://127.0.0.1:80/readyz
sudo -u harbordesk env HARBORDESK_DATA_DIR=/var/lib/harbordesk /usr/local/bin/harbordesk --healthcheck
sudo systemctl restart harbordesk
sudo systemctl stop harbordesk
```

- `/healthz` 用于进程存活探针（liveness）。
- `/readyz` 用于服务就绪探针（readiness）。

设置页的“网络与端口 → HTTP 管理端口”可以修改工作台端口，保存在统一 SQLite 配置库。保存后当前入口继续可用，点击“重启工作台”后生效；进程内重启不会停止 Docker 中的应用容器。

`PORT` 是首次启动时的默认值，已有界面保存值时以配置库为准。`--healthcheck` 会读取实际运行端口，因此保存新端口但尚未重启时仍检查原端口；重启后自动检查新端口。修改 `HOST` 后应传入相同主机地址和数据目录。

若保存了错误端口导致无法访问，可先停止原服务，以相同用户、环境和数据目录运行 `harbordesk --http-port 8090`，将配置库的管理端口恢复为 8090，再恢复原来的 systemd 启动方式。

服务默认启动真实模式，`HARBORDESK_DEMO=0`。不要开启演示模式来替代 Docker 连接问题。Rootless Docker 使用不同 socket 和用户会话，本模板以常见的 rootful Docker 为基准。

## 6. 更新、备份与移除

更新前保留旧可执行文件；推荐直接重跑 `install.sh`（支持 `--checksum`）。手动更新时停止服务，替换 `/usr/local/bin/harbordesk` 后再启动，保留环境配置。停止工作台不会主动停止由 Docker 管理的应用容器。

完整实例备份应先停止 HarborDesk，再复制 `/var/lib/harbordesk`、`/etc/harbordesk` 和 `/opt/stacks`，随后启动。数据目录包含凭证与私钥，备份时保持受限权限。应用数据、绑定挂载目录及 Docker 数据卷仍需单独备份；“备份与恢复”页的配置备份不包含这些业务数据。

停用工作台执行 `sudo systemctl disable --now harbordesk`；此操作不会卸载 Docker 或删除应用容器、数据卷和 NAS 文件。

可运行 `bash deploy/linux/install_test.sh` 验证安装、保留配置升级、原子回滚不覆盖 `.previous`、SHA-256 校验、apt 源清理和二进制架构检查；该测试使用临时目录和模拟 systemd，不修改系统安装。
