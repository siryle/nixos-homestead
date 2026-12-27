# HarborDesk 源码

`src/` 初始完整导入 HarborDesk，当前版本为 `v1.2.4`（以 `src/VERSION` 为准）；历史来源为 `D:\Gitea\HarborDesk`
的 main 分支提交 `f8df3dd`（经典侧栏版）。

包含 Git 跟踪的后端、前端、锁文件、测试、部署参考、文档及历史验证日志（`docs/validation/`）。
不包含原仓库的 `.git`、`node_modules`、运行数据、密钥、`bin` 构建目录、
重复的 NixOS 参考模块
（`deploy/nixos/harbordesk-syshelper.nix`，正式模块位于 `nixos/modules/harbordesk-syshelper.nix`）
以及前端构建产物（`internal/webui/dist/`，由 Nix 构建时通过 `buildNpmPackage` 现场生成）。
原仓库保持独立；此次复制源码快照，不改写两个仓库的提交历史。

后续直接在本项目的 `src/` 内维护应用。default.nix 从 src/VERSION
读取版本，按 package-lock.json 构建前端，再编译带嵌入前端的主程序和
syshelper，两者继续由现有 NixOS 服务模块引用。
启用仓库提交钩子（`git config core.hooksPath .githooks`）后，`.githooks/pre-commit` 会在功能代码变更提交时自动递增 HarborDesk 版本号，CI 会通过 `node nixos/packages/harbordesk/src/scripts/bump-version.mjs --check` 校验版本一致性。

修改依赖时，更新 Go/npm 锁文件和 default.nix 中相应的固定依赖哈希。
只修改业务代码不需要更新依赖哈希。

当前固定 Go 1.27.5 源码及其校验和，满足 go.mod 要求；Nixpkgs 其他输入
继续使用本项目的 flake.lock。前端测试与可离线运行的 Go 单元测试（含 `./internal/fileshelf/...` 与 `./internal/server`）均随
Nix 构建执行。`default.nix` 的 `source` 过滤会保留 `scripts/`（供 `web/test/version.test.mjs` 引用），并排除 `.version-state.json`、`deploy/` 和 `docs/`。

仓库根目录构建：

```sh
nix build --no-write-lock-file path:./nixos#harbordesk
```

开发前端在 `src/web` 内运行 npm ci、npm run build 和 npm test；
脱离 Nix 在 `src/` 内运行 `go build` 或 `go test ./internal/webui` 前，
需先在 `src/web` 执行 `npm run build` 生成 `internal/webui/dist/`。
后端其他离线包可直接在 `src/` 内运行 `go test ./...`。
