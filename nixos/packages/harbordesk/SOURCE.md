# HarborDesk 源码说明

`src/` 保存 HarborDesk 的完整应用源码（当前版本见 [VERSION](src/VERSION)）。历史初始快照来自 `D:\Gitea\HarborDesk` 的 `main` 分支提交 `f8df3dd`（经典侧栏版），此后直接在本仓库内维护。

## 目录边界

- **包含**：后端 Go 代码、前端 React/Vite 代码、依赖锁文件、测试、部署参考和说明文档。
- **不包含**：原仓库 `.git`、`node_modules`、运行数据、密钥、`bin/` 构建目录、本地 `docs/validation/` 验证日志、重复的参考模块（`deploy/nixos/harbordesk-syshelper.nix`，正式模块位于 `nixos/modules/harbordesk-syshelper.nix`），以及前端产物 `internal/webui/dist/`（由 Nix 构建现场生成）。

## 构建与测试

[default.nix](default.nix) 从 `src/VERSION` 读取版本号（当前 `v1.5.1`，基线 `9aa64ce` / `system-88-link`），按 `web/package-lock.json` 构建前端，再编译嵌入前端的 `harbordesk` 与 `harbordesk-syshelper`。当 `nixpkgs` 自带 Go 版本低于 `1.27.5` 时，会通过 `lib.versionOlder go.version "1.27.5"` 条件覆盖至 Go `1.27.5` 源码以满足 `go.mod` 要求。前端依赖包含懒加载 Office 文档预览库 `docx-preview`、`jszip` 与 `pptxtojson`（仅支持 `.docx`/`.xlsx`/`.pptx`，不含旧版 `.doc`/`.xls`/`.ppt`）。

```sh
# 使用 Nix 完整构建（含前端 npm test 与 Go 离线单测）
nix build --no-write-lock-file path:./nixos#harbordesk

# 本地开发前端
cd nixos/packages/harbordesk/src/web && npm ci && npm run build && npm test

# 本地运行 Go 测试（测试 ./internal/webui 前需先执行前端 npm run build）
cd nixos/packages/harbordesk/src && go test ./...
```

> `default.nix` 的源码过滤会保留 `scripts/`（供 `web/test/version.test.mjs` 引用），并排除 `.version-state.json`、`deploy/` 与 `docs/`。

## 依赖与版本维护

- **只改业务代码**：无需修改依赖哈希。
- **改动依赖**：同步更新 `go.mod`/`go.sum` 或 `web/package-lock.json`，并更新 [default.nix](default.nix) 中的 `vendorHash` / `npmDepsHash`。
- **自动递增版本**：执行 `git config core.hooksPath .githooks` 后，`.githooks/pre-commit` 会在功能代码提交时自动更新版本号；校验命令为：
  ```sh
  node nixos/packages/harbordesk/src/scripts/bump-version.mjs --check
  ```
