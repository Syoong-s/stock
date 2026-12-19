# 开发、测试与发布

普通使用者下载 Windows ZIP 后按[快速入门](docs/快速入门.txt)运行即可。以下步骤用于复现构建或贡献代码。

## 环境和结构

本地使用 Go 1.26.12、Node.js 22.22.1 与 npm 10.9.4 验证。建议使用 Go 1.26 系列已修复安全问题的补丁版本，以及 Node.js 22.12 或更高的受支持版本。构建机可用 Linux 或 Windows。桌面程序的目标为 Windows 11，运行时使用 [WebView2](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/distribution)。

| 位置 | 职责 |
| --- | --- |
| [app/main_windows.go](app/main_windows.go) | Windows 窗口、单实例控制、嵌入资源与受限系统操作 |
| [app/internal/desk](app/internal/desk) | 订阅、定时刷新、模型调度、研究确认与记录 |
| [app/internal/market](app/internal/market) | 行情协议、单位、日历、七天窗口和时效检查 |
| [app/internal/model](app/internal/model) | 特征、训练、滚动验证、多模型组合及云端修正 |
| [app/internal/research](app/internal/research) | 研究提示词、服务协议、结构化解码与来源过滤 |
| [app/internal/store](app/internal/store) | 本地文件写入和 Windows 凭据保护 |
| [app/internal/example](app/internal/example) | 固定时钟与合成行情 |
| [app/frontend](app/frontend) | React 桌面界面、原始图标、布局和交互测试 |
| [app/cmd/preview](app/cmd/preview) | 仅用于开发和测试的离线替身 |
| [app/cmd/package](app/cmd/package) | Windows 图标、DPI 清单、版本信息、许可证和发布包 |

Go 的直接和传递依赖锁定在 [go.mod](app/go.mod) 和 [go.sum](app/go.sum)，包括 Wails v2.17.4 与 winres v0.3.1。前端使用 [package.json](app/frontend/package.json) 及 [package-lock.json](app/frontend/package-lock.json)，含 React 19、Vite 8、TypeScript 7 和 Playwright。无需安装 Wails CLI、Python、Pixi 或 GPU 库。

## 从仓库根目录构建

```sh
cd app/frontend
npm ci
npm run build
cd ..
go mod download
go mod verify
go run ./cmd/package -version v0.1.0
```

前端先生成嵌入资源与图标。打包命令默认使用当前仓库的 `release/` 输出目录，含 x64、ARM64 两个解压目录、两个 ZIP 与 `SHA256SUMS.txt`。Windows 上双击解压目录中的 `Guanwei.exe`。使用 PowerShell 的计算机若只能运行 npm 的 CMD 入口，可使用 `npm.cmd`。

在仓库根目录核对 ZIP 校验值。Linux 使用下列命令。

```sh
cd release
sha256sum -c SHA256SUMS.txt
```

Windows PowerShell 可以将下面两项输出逐个与同一版本的校验清单比较。

```powershell
Get-FileHash -Algorithm SHA256 -Path .\release\*.zip
Get-Content .\release\SHA256SUMS.txt
```

## 自动化检查

在 `app/` 下执行 Go 检查。Linux 支持竞争检测时，另运行 `go test -race ./...`。原生 Windows 测试会覆盖 DPAPI、并发文件读写和重命名。跨平台运行纯后端测试时无需界面资源。

```sh
go test ./internal/...
go vet ./...
go mod tidy -diff
go test -run '^$' -bench . -benchmem ./internal/model
```

若需与[模型说明](docs/MODEL.md)中的开发机计时对照，可在 Linux 的 `app/` 下运行 `GOMAXPROCS=2 go test -run '^$' -bench . -benchmem -benchtime=2s -count=2 ./internal/model`。基准只使用固定种子的合成样本。

以下为可选的 Linux 小样本检查。第一条只向上交所申请年度页面。第二条向公开行情服务请求八只股票的行情，代码为 600519、000001、920001、688981、601318、002594、300750 和 688041，不调用付费 AI。市场数据随日期变化，结果不能作为固定回归目标。

```sh
GUANWEI_LIVE=1 go test -count=1 -v -run TestLiveCalendar ./internal/market
GUANWEI_LIVE=1 go test -count=1 -v -run TestLiveFeed ./internal/model
```

在 `app/frontend/` 下执行前端检查。先完成 npm ci。Linux 机器缺少浏览器系统库时，按 [Playwright 的 CI 说明](https://playwright.dev/docs/ci)安装依赖和中文字体。

```sh
npm run check
npm run format:check
npx playwright install chromium --only-shell
npm test
```

测试会启动并关闭两个回环服务，使用临时目录和虚构数据，禁止使用真实密钥。可设置 `GUANWEI_SHOTS` 为绝对输出目录，检查截图。也可在两个终端分别进入 `app/` 运行 `go run ./cmd/preview` 和进入 `app/frontend/` 运行 `npm run dev`，浏览器打开 `http://127.0.0.1:5173`。开发预览的密钥固定为 `demo-key`，不会访问真实 AI 接口。

### 提交检查清单

- Go 文件用 gofmt 格式化，前端用 `npm run format`。公开行为变更请补充对应测试和中文说明。
- 模型变更需检查时间顺序、最新行情和目标间隔，报告同一数据区间的历史频率基线。样本少或无改进的结果也要保留。
- 联网和存储变更需覆盖无密钥、联网失败、空数据、字段缺失、错误代码、取消、过期、重启和中途取消订阅。
- 在浅色、深色以及大字号小窗口下检查搜索、指南、行情图、模型详情、设置、下拉列表、研究确认和取消订阅。验证 Tab、Esc、方向键、滚动与焦点恢复。界面截图请使用合成数据。
- 不提交本地数据、真实密钥、API 回复、行情样本、工具缓存或二进制产物。

### Windows 复核

在测试账户或独立数据目录中解压运行目标架构包。检查程序图标、窗口缩放、重复启动、休眠后恢复、两只以上订阅、暂停与重启保留、预览取消、数据路径与密钥移除。不要为了测试而发送实际付费请求。ARM64 必须有对应硬件或合适的 Windows 环境才能确认实际运行。

## 首次推送与发布

1. 在 GitHub 创建一个空仓库，确认允许执行 Actions。将它的地址添加为本地 `origin`，推送 `main`。无需上传 `release/` 目录。
2. [Windows builds](.github/workflows/windows.yml) 在分支和拉取请求上运行验证，生成可检查的 `portable-windows` 构建产物。普通分支不发布 Release。
3. 核对版本和提交后推送对应的 `v主版本.次版本.补丁号` 标签，例如 `git push origin v0.1.0`。已有本地标签时无需重建。后续新版本请同步更新前端版本、锁文件、变更记录与入门说明。
4. 标签工作流等待原生 Windows 测试和 Linux 验证均通过，重新核验两份 ZIP 后，通过 [GitHub CLI](https://cli.github.com/manual/gh_release_create) 创建 Release。只有发布作业申请内容写权限，无需市场或 AI 密钥。

工作流使用固定提交的官方 Actions。若组织限制发布权限，需由仓库维护者核对 Actions 设置。校验结果以实际构建版本对应的清单为准。
