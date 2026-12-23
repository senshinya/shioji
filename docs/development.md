# Shioji 开发指南

构建依赖与命令见 [从源码构建](../README.md#从源码构建)。以下命令在仓库根目录执行。

## 双进程调试

```bash
# 终端 1 · Worker
env -u GOROOT go run ./cmd/shioji-worker

# 终端 2 · GUI
env -u GOROOT go run ./cmd/shioji --no-start-worker
```

隔离调试时，两个进程使用同一 Worker 状态目录。

```bash
env -u GOROOT go run ./cmd/shioji-worker --state-dir /tmp/shioji-dev-worker
env -u GOROOT go run ./cmd/shioji --no-start-worker \
  --worker-state /tmp/shioji-dev-worker \
  --client-state /tmp/shioji-dev-client.json
```

## 本地数据

| 数据 | 路径 | 权限 |
| --- | --- | --- |
| Worker 状态 | `~/Library/Application Support/Shioji/worker/` | `0700` |
| 客户端状态与草稿 | `~/Library/Application Support/Shioji/client/state.json` | `0600` |

退出 GUI 不会停止 Worker。会话运行环境默认闲置 20 分钟后回收，归档时立即回收。

## 测试与校验

```bash
# Go 测试与竞态检测
env -u GOROOT go test ./...
env -u GOROOT go test -race ./...

# 设计基线、第三方许可与 Codex 录制夹具
python3 scripts/verify-design-freeze.py --repository
python3 scripts/generate-third-party-notices.py --check
python3 scripts/verify-codex-recordings.py

# Swift 权限桥与发布脚本
swift test --package-path native/permission-flow --scratch-path build/native/permission-flow --force-resolved-versions
python3 -m unittest discover -s scripts -p 'test_*.py'
```

Codex 录制测试离线运行，使用脱敏夹具。

## 目录结构

| 路径 | 职责 |
| --- | --- |
| `cmd/shioji` | macOS 桌面端 |
| `cmd/shioji-mobile` | iOS、iPadOS 和 Android 客户端 |
| `cmd/shioji-worker` | 会话、队列、Git、PTY |
| `cmd/shioji-runtime` | macOS 后台服务与 Tailnet |
| `cmd/shioji-update` | 原生更新器 |
| `internal` | 领域模型、Agent 适配器、传输、Worker、UI |
| `native` | Swift 权限桥 |
| `packaging` | 各平台构建、签名与 macOS 公证 |
| `third_party/mygo` | Shioji 定制版 MyGo |
| `docs` | 设计、协议与发布文档 |
