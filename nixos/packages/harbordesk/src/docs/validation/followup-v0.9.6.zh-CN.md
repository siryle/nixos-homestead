# v0.9.6 追加审查与修复

日期：2026-12-24。基于 v0.9.5 继续检查，按家庭 NAS、少量并发用户的场景判断。本轮只构建 amd64；旧 arm64 文件没有重新生成，也不属于本次发布产物。

本轮沿上传、目录复制/归档、任务状态和网关设置保存路径复查，并检查了上传会话、本地及跨后端发布、WebDAV 暂存写入、DDNS 更新/调度和 OpenWrt RPC 错误处理。属于追加的定向审查，不表示重新逐行审查整个仓库，也不保证所有输入组合均无缺陷。上轮范围与结果见 [v0.9.5 报告](report.zh-CN.md)。

## 新确认并修复的 5 类遗漏

| 问题与触发条件 | 修复与证据 |
|---|---|
| 批量上传中前一个文件成功、后一个文件失败或取消，列表没有刷新已完成的文件 | 失败分支在已有成功文件时触发刷新；继续保留未完成文件和可重试会话。现有上传回归增加部分成功时的刷新断言，修复前失败、修复后通过。 |
| 切换任务弹窗后仍显示上一项的完成状态/日志；任务列表也可能收到旧连接排队的事件 | 切换时清空详情、错误及取消确认；关闭连接后忽略旧回调，并核对事件任务 ID。新增延迟事件回归，修复前显示旧结果、修复后通过。 |
| 网关初次读取失败后，保存按钮仍启用，可用默认 8443 和空限制覆盖现有配置；外部统一保存回调同样可触发 | 成功加载前锁定字段和保存；统一保存回调拒绝执行，提供“重新加载”。回归确认初次读取失败不会发送 PUT，重新加载成功后可以保存。 |
| 本地和 SMB 的 ZIP 下载只写文件，空目录与空子目录丢失 | 归档中显式写入目录条目，包括选中的根目录。验证空目录、嵌套目录和普通文件均存在；SMB 路径在真实 Samba SMB3 共享上通过。 |
| 复制含文件的 0555 只读目录时，新目录先获得只读权限，服务用户无法继续创建子项 | 复制期间为新目录保留拥有者读写执行权限，填充后恢复来源目录的准确权限，恢复失败也会返回错误。NixOS 的 harbordesk 非 root 用户先复现 permission denied，修复后内容与 0555 模式均正确。 |

修改位置：`FileActionModal.tsx`、`TaskCenter.tsx`、`GatewaySettingsPanel.tsx`、`fsops/fsops.go`、`smbclient/client.go`。新增 Go 回归位于 `archive_roundtrip_test.go`、`copy_permissions_unix_test.go`、`archive_integration_test.go`；前端回归位于 `web/test/workflows.test.mjs`。

## 验证

- 71 项 Node/jsdom 前端测试通过；TypeScript/Vite 构建通过。
- `go test ./...`、`go vet ./...`、`git diff --check` 通过。本地没有 SMB 测试配置时，SMB 集成测试会跳过；下面的真实 Linux 运行已显式配置并执行该测试。
- VMware NixOS 上，以 harbordesk 非 root 用户运行 fsops、smbclient、storage 三个包，共 13 项顶层测试，全部通过，零跳过。使用独立 Samba SMB3 共享和随机临时凭据；见 [Linux 测试日志](followup-linux-tests.log)。
- 最终 v0.9.6 Linux amd64 二进制由独立 systemd 服务启动，验证三个模块初始化、真实 Docker 连接、重启后健康检查及登录会话持久化；见 [最终包运行结果](followup-smoke.json)。本次关闭独立测试进程的 HTTPS 代理监听，避免占用原服务端口，未据此声称验证公网反代或 ACME。
- 两组独立测试资源均已清理，原 HarborDesk 服务和健康检查正常；见 [清理记录](followup-cleanup.log)。没有升级或停止原生产服务，也没有修改原 NAS 数据。

## 发布产物

版本 **v0.9.6**。生成 Linux amd64 二进制及 tar.gz，并更新 Windows amd64 可执行文件。tar.gz 根目录仅含 `harbordesk-linux-amd64`，沿用现有升级格式。大小及 SHA256 见 [产物清单](artifacts-v0.9.6.json)。

Linux amd64 tar.gz 的 SHA256：

```text
45cab0f324e1f94ab8e71b387799fe5f039b3d11ee4ac27f30ad695cb0c44858
```

115 账号级操作、真实 OpenWrt、公网 DNS/ACME 签发续期仍没有测试授权/凭据及域名，未完成端到端验证。本轮前端测试没有重新执行真实浏览器自动化；上轮浏览器验证结果仅对应当时版本。
