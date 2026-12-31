# HarborDesk iPhone 客户端（原生 SwiftUI）

参考飞牛 fnOS 移动端交互范式打造的 **HarborDesk 原生 iOS（iPhone 专属）客户端**，直接对接 `nixos-homestead` 后端现有 `/api/*` 与 SSE 接口，不包含桌面多窗口模式。

## 功能模块（5 Tab 架构）

- **首页**：主机在线状态、NixOS 当前世代、SSE 后台任务进度条、CPU/温度/风扇与内存/UPS Bento 环形仪表、存储池容量条、4×2 常用功能宫格、全局搜索与任务中心。
- **文件**：多挂载卷切换（本地盘 / SSD / 115 / SMB）、星标 / 外链 / 回收站快捷视图、面包屑路径导航、列表与宫格切换、iOS 原生 `QuickLook` 预览（图片 / 视频 / PDF / Office）、相册 (`PhotosPicker`) 与系统「文件」App 分片上传、外链创建与复制。
- **容器**：容器 / Compose 栈 / 镜像 / 网络与卷卡片视图，支持端口一键跳转 Safari、启停重启、拉取更新与容器实时日志查看。
- **监控**：原生 Swift Charts 历史曲线（CPU & 内存、网络 Rx/Tx、磁盘读写 I/O，支持 `1h / 6h / 24h / 7d`）、硬件温度与风扇传感器、安全与保护 3 卡概览（数据备份 / UPS / SnapRAID）。
- **我的**：NixOS 更新与世代、磁盘管理与 SMART、数据备份（Restic/Rclone 立即运行与历史）、UPS 保护、网络管理、SMB3 文件共享、运行日志、外观主题、钥匙串 + Face ID 快速登录、以及主机电源控制（含 5 秒倒计时取消保护）。

## 构建与运行

需要 macOS + Xcode 16+（以及可选 `xcodegen`）：

```bash
cd ios
xcodegen generate   # 修改 project.yml 或增删文件后重新生成工程
open HarborDesk.xcodeproj
```

### 命令行构建与单测（Simulator）

在仓库根目录运行以下命令，脚本会选择已安装的 iPhone 模拟器。

```bash
bash scripts/test-ios.sh
```

Gitea 上配置带 Xcode 的 `macos` 执行器，并将仓库变量 `HARBORDESK_IOS_CI` 设为 `true` 即可启用测试。任务接口样本由 Go、Web 和 iOS 共用，构建时保留仓库目录结构。

上传以 4 MiB 分片进行。iOS 挂起时可继续传输当前分片。应用退出后，重新选择同一文件、同一服务器账号及目标目录，可在服务端会话有效期间续传。主动取消将尝试清理服务端分片。网络中断时保留续传记录，清除本地列表只隐藏当前批次。预览缓存按服务器和账号区分，缺少版本信息的文件会重新下载。

### 安装到真机 iPhone

1. 在 Xcode 打开 `ios/HarborDesk.xcodeproj`，选中 `HarborDesk` Target → **Signing & Capabilities**。
2. 选择您的 Apple 开发者账号（Personal Team 即可自签安装），按需修改 Bundle Identifier。
3. 连接 iPhone 后点击 **Run (⌘R)**；首次启动输入 NAS 地址（默认 `http://10.10.10.10`）与账号即可连接。
