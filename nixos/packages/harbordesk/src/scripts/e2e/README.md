# VMware NixOS 验证脚本

这些脚本在 Windows 通过现有 SSH 密钥连接专用 NixOS 测试 VM。VM 需已有 `harbordesk` 用户/组、Docker Engine/Compose、Samba 及 admin 免密 sudo。它们不是生产安装脚本，也不修改 NixOS 声明式生产配置。

本轮配置使用 `20261224-094`，Docker 测试资源固定为 `hd-e2e-094*`，请勿将它们用于现有业务资源。执行前检查配置中的 VM 和专用数据路径。

1. 将 `config.example.json` 复制为忽略的 `bin/e2e-config.json`，填写测试密钥路径和 known_hosts。
2. 预先将 Linux amd64 二进制安装到 `<root>/bin/harbordesk`；创建由 harbordesk 用户可写的 `<root>/{data,stacks,mounts,home,evidence}`。`root` 必须是 `/srv/storage/harbordesk-e2e-<runId>`，不得指向生产数据。SSH/scp 助手在 `vm.mjs`。
3. `node scripts/e2e/setup.mjs` 创建独立 Samba 配置、临时 systemd 单元、测试账号及 SSH 隧道。生成的密码和会话只写入忽略的 `bin` 文件，禁止提交。
4. `node scripts/e2e/live.mjs` 运行真实 SMB/Docker/Compose/控制台/数据卷/WebDAV 验证。
5. `node scripts/e2e/frontend-protocol.mjs` 使用实际前端适配器验证 Docker 接口契约（Linky/DDNS 已移除）。
6. 浏览器 SMB 故障恢复检查生成 `ui-retry.txt` 后，可运行 `node scripts/e2e/permissions.mjs` 验证跨后端权限和真实 WebDAV 跨盘 MOVE。需要独立的 `/srv/data-ssd` 文件系统。
7. `node scripts/e2e/runtime.mjs` 停止独立工作台，备份并恢复到独立 XFS SSD、将栈恢复到 ext4，验证账号和重启持久化。不会停止生产工作台。
8. 完成后运行 `node scripts/e2e/cleanup.mjs`，仅清理专用服务、数据和 Docker 测试资源。另关闭本次 SSH 隧道与浏览器标签。保留共享 Alpine 镜像缓存。

`coverage.mjs` 记录人工已读行段和源文件 SHA256；源文件改变会自动清除其过期覆盖记录。它不执行测试。报告与测试结果位于 `docs/validation`，外部 115/OpenWrt/ACME 授权状态单独列明。

## v0.9.6 追加回归

`followup.mjs` 使用固定的独立目录 `/srv/storage/harbordesk-audit-20261224-096`、回环 SMB3 端口 1446 和临时 systemd 单元。执行前将 fsops、smbclient、storage 三个包的 Linux amd64 静态测试程序分别编译到 `bin/audit-096-<包名>.test`（`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c`）。运行 `node scripts/e2e/followup.mjs`，验证只读目录复制、ZIP 空目录和存储回归，并在 finally 中清理自己的资源。真实 SMB 测试的凭据仅在进程中生成。

`node scripts/e2e/followup-smoke.mjs` 验证 `bin/harbordesk-linux-amd64` 最终 v0.9.6 包。使用另一独立目录和回环端口 18096，测试 systemd 重启、会话持久化和 Docker 连接后清理。两个脚本拒绝覆盖已有测试目录；仍需 `vm.mjs` 所用 SSH 配置、VM 中 harbordesk 用户及现有 Docker/Samba。它们不需要 SSH 转发或浏览器，不修改原工作台及 NAS 数据。

## v0.9.7 端口和重启验证

`node scripts/e2e/ports.mjs` 需要最新 Linux amd64 二进制，以及用 `go test -c` 交叉编译到 `bin/ports-097-server.test` 的 internal/server 测试程序。脚本使用独立 `/srv/storage/harbordesk-ports-20261224-097`、临时 systemd 单元和 18097/18098 端口，验证管理端口、程序内重启、健康检查、外部 systemd 重启及会话持久化。额外创建一个带专用标签的临时 Alpine 容器，核对其持续运行和启动时间。测试镜像需已缓存在 VM；不会更改生产服务。finally 中按固定目录、单元名及容器标签清理本次资源。
