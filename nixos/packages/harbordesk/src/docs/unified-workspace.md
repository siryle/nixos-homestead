# HarborDesk 统一配置、目录与运维

HarborDesk 将 **FileShelf** 与 **StackPier** 作为内部功能库运行在同一个 Go 进程内：共用一个 `harbordesk.db`、统一登录会话、统一任务中心、按用途划分的目录结构，以及覆盖整站配置的备份与恢复。宿主机特权管理（SMB / NetworkManager / 磁盘）通过独立的 `harbordesk-syshelper` Unix Socket 隔离执行，参见 [NixOS 原生集成说明](../deploy/nixos/README.md)。

原 Linky 网关模块（反向代理 / DDNS / ACME / 16601 / 8443）已移除；下文涉及 `legacy/` 和旧版 `linky/` 目录的说明仅用于从历史版本升级时的兼容归档。

## 管理入口与探针

- **工作台管理入口**：由同一组 `HOST` / `PORT` 设置，新部署默认 `127.0.0.1:80`（NixOS 安装模板为局域网 `0.0.0.0:80`）；已有数据库中保存的端口继续优先使用。文件、容器、宿主机管理与系统设置共用 `harbordesk_session` 会话。
- **健康与就绪探针**：`/healthz`（存活检查）与 `/readyz`（就绪检查）。
- 账号创建、密码修改和目录权限管理统一位于 **设置 → 用户与权限**。

## 外网分享地址

使用外部反向代理发布 HarborDesk 时，在 **文件空间 → 外链分享 → 分享地址设置** 中填写完整外网地址，例如 `https://share.example.com:8443`。支持 HTTP、HTTPS、自定义端口及 IPv6 地址；地址不含路径、查询参数或片段，反向代理需将该域名根路径转发到 HarborDesk。

保存后立即用于新建分享弹窗和已有分享列表中的链接显示、跳转及复制，分享令牌和有效期保持不变。留空则使用浏览器当前访问地址。设置保存在统一数据库的 `workspace_documents.sharing` 文档中，包含在完整工作台备份内；管理 API 为 `GET/PUT /api/harbordesk/settings/sharing`（仅管理员），请求和响应格式为 `{"baseUrl":"https://share.example.com:8443"}`。

## 统一数据目录结构（按用途划分）

以默认原生部署目录 `/var/lib/harbordesk` 为例：

| 路径 | 用途 |
| --- | --- |
| `harbordesk.db` | 用户、权限、挂载、分享、文件索引，以及 `workspace_documents`（`containers` / `tasks` / 历史兼容记录） |
| `secret.key` | 统一会话与加密挂载凭据密钥 |
| `cache/thumbnails` | 图片/视频缩略图缓存 |
| `cache/uploads` | 分片上传临时目录 |
| `docker/` | Docker CLI 仓库登录凭据与上下文 |
| `tasks/` | 容器与编排任务输出日志（`tasks/demo` 为演示模式） |
| `backups/containers/` | StackPier 单次/定时应用栈配置归档 |
| `backups/workspace/` | 完整工作台配置备份（ZIP，`harbordesk/workspace-v1`） |
| `logs/` | 工作台运行日志与操作审计 |
| `runtime/` | 布局迁移标记 (`layout.json`) 与运行时状态 |
| `legacy/` | *（仅升级兼容）* 旧版 `fileshelf/`、`stackpier/`、`linky/` 目录迁移归档及升级前快照 (`pre-layout.db`) |

托管应用栈 Compose 与 `.env` 位于 `HARBORDESK_STACKS_DIR`（默认 `/opt/stacks`）。

`harbordesk-syshelper` 的持久化状态目录默认由系统独立管理（如 NixOS 下的 `/srv/storage/appdata/harbordesk/syshelper`，保持 `root:root 0750`），避免非特权主进程绕过校验篡改配置。

## 统一任务中心

文件操作、容器与 Compose 任务和完整工作台备份全部汇入同一任务中心（`/api/harbordesk/tasks`）：

- `files`：文件上传/复制/移动/压缩/解压
- `containers`：应用栈与容器启停、拉取、构建、镜像推送/清理、数据卷清理（仅管理员）
- `system`：完整工作台配置备份（仅管理员）

## 完整工作台备份与恢复

- **在线创建/下载/删除**：进入 **设置 → 备份与恢复 → 完整工作台配置备份**（API：`/api/harbordesk/backups`）。
- **备份内容**：一致性 SQLite 快照（`VACUUM INTO`）、`secret.key`、`docker/`、`tasks/`、`logs/` 及托管栈的 Compose/`.env`（排除缓存、上传分片、历史备份、迁移归档、NAS 业务文件与 Docker 数据卷）。
- **离线 CLI 备份与恢复**（服务停止状态下执行）：

```bash
# 离线备份
sudo env HARBORDESK_DATA_DIR=/var/lib/harbordesk HARBORDESK_STACKS_DIR=/opt/stacks \
  /usr/local/bin/harbordesk --backup /tmp/harbordesk-backup.zip

# 恢复到空目录（自动校验 ZIP、数据库完整性与密钥）
sudo env HARBORDESK_DATA_DIR=/var/lib/harbordesk-restored HARBORDESK_STACKS_DIR=/opt/stacks-restored \
  /usr/local/bin/harbordesk --restore /tmp/harbordesk-backup.zip
```

## 从旧版本升级与回退（兼容说明）

保持原 `HARBORDESK_DATA_DIR` 和 `HARBORDESK_STACKS_DIR` 运行 `install.sh` 即可：

1. 启动时在实例锁保护下自动创建新目录结构，并将旧版 `fileshelf/`、`stackpier/`、`linky/` 中所需资源迁移或归档。
2. 通过 SQLite 一致性快照保留升级前数据库到 `legacy/pre-layout.db`，将旧配置导入 `harbordesk.db`。
3. 完成后将旧目录移入 `legacy/` 归档，不再作为活跃配置来源。
4. 若安装脚本检测到新版启动失败，会自动执行 `--prepare-rollback` 将旧目录与升级前数据库恢复回原位，同时把失败期间产生的新目录保留到 `legacy/failed-upgrade-*`；且原 `.previous` 备份不会被失败升级覆盖。
