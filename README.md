# Auto Photo · Linux v0.6 候选版

[摄影工作流设计与版本规划](docs/ROADMAP.md) · [工作流与验收](docs/WORKFLOW.md) · [双模型评测](docs/EVALUATION.md)

面向 Linux x86_64 的本地摄影工作区。用中文表达找图、选片和修图要求，在照片上确认范围、检查试色并交付。客户端使用 Go、MyGo Native 和进程内 SQLite FTS5。日常浏览不需要网络、账号和显影器。

**直接运行**　解压发布包后打开 `auto-photo`。也可运行 `install.sh` 加入当前用户的应用菜单。详细步骤见[安装与使用](docs/INSTALL.md)。

**范围**　默认索引目录首层，可开启递归。支持 Sony ARW、可校验的 CFA DNG 和 JPEG 修图，使用 RawTherapee CLI 5.13。原片及已有侧车只读。原尺寸预设交付 4:4:4 sRGB JPEG，分享和预览预设交付 4:2:0 sRGB JPEG。模型通过 Chat Completions 或 Responses 工作。只向已授权连接发送重新编码、去元数据的预览。导出要求支持安全硬链接的目标文件系统。

## 一组照片怎样交付

1. 拖入照片或目录。在照片库点「本地初筛」即可离线比较连拍。点「AI 选片」可在授权后让模型推荐，按 P 或 X 调整名单。
2. 勾选照片，按 E 打开「修图」，选择风格和强度，再点「创建修图方案」或「三种试色」。在创作空间按住 B 看基准，按 C 分割对比。默认需要逐次授权。
3. 采用试色后逐张检查提示，个别照片可以单独修订。用交付清单汇集不同版本，核对后导出。详见[使用提示](docs/INSTALL.md#使用提示)和[第二代显影](docs/RENDERING-V2.md)。

## 体验多场景样片

当前工作区中的 `dist/open-color24.sh` 打开独立的演示图库。包括 8 个相册、24 份来自不同摄影师的 Sony ARW、24 套真实识别与显影记录。查看照片后打开「整理与信息」，点选已有版本，再点「打开对比」。也可以从任务中心按样片名定位作品，点「在创作空间打开」。全部结果可离线查看，演示库没有模型密钥或用户的私人照片。

- [原图出处、预览与摄影作者](docs/SAMPLES.md) · [双模型盲评](docs/EVALUATION.md) · [独立图库截图](docs/samples/library.png)
- [从照片打开版本](docs/samples/inspector.png) · [双图对比](docs/samples/compare.png)

测试原片和工作文件体积较大，单独保存在 `dist/Color24` 和 `dist/Color24-workspace`。发行包及源码压缩包均不包含完整 ARW 或用户数据库。工作区记录本机绝对路径，其他机器可按[评测指引](qa/study/README.md)重建。需要完整下载测试样片时，在源码目录执行 `go run ./qa/fixtures -download`。许可与校验和见 [Color 24 清单](qa/fixtures/sources.json)。

## 从源码启动

```sh
make test
go run -tags sqlite_fts5 ./cmd/autophoto
make package
```

**本机桌面验收**　在已登录的 Linux 图形会话中，首次执行 `make desktop-setup`，之后用 `make desktop-test` 顺序运行 MyGo Automation 和 AT-SPI + Dogtail。用 `make desktop-live` 打开可供 AI 操作的窗口。直接使用当前桌面和临时测试图库，详见[本机 AI 桌面测试](docs/WORKFLOW.md#本机-ai-桌面测试)。

可用 `-data /absolute/private/workspace` 隔离图库和配置，`-import /absolute/photos` 指定启动后导入的目录。默认状态保存在 XDG 用户数据目录下的 `auto-photo` 中。应用不监听网络端口。单个工作区只允许一个运行实例。密钥优先通过 Secret Service 保存，不可用时只保存在内存。

## 交付与验证

- [验收记录及已知边界](docs/ACCEPTANCE.md) · [整机性能](docs/PERFORMANCE.md) · [图库基准](docs/CATALOG.md)
- [SQLite 选择](docs/SQLITE.md) · [色彩管理](docs/COLOR.md) · [显影与发布](internal/adapters/rawtherapee/README.md)
- [产品需求](PRD.md) · [技术架构](ARCHITECTURE.md)

发布包不含样片、用户数据库、API 密钥、测试工具和显影器。开发机如需复验，使用下列命令。公开样片来源及校验值见显影说明。

```sh
go vet -tags sqlite_fts5 ./...
go test -race -count=1 -tags sqlite_fts5 ./...
export AUTOPHOTO_TEST_ARW=/path/to/a7m3.ARW
AUTOPHOTO_TEST_WIDTH=6000 AUTOPHOTO_TEST_HEIGHT=4000 go test -tags sqlite_fts5 -count=1 ./...
qa/clean/run.sh "$AUTOPHOTO_TEST_ARW"
qa/clean/engine.sh "$AUTOPHOTO_TEST_ARW"
```

常规测试使用临时 SQLite、合成样片和回环模拟服务。容器测试需要 Docker，构建测试环境与托管引擎安装需要网络。桌面压测脚本单独使用 Python、X11 和 Xvfb，无需打入客户端。

## 真实模型测试

默认关闭。可选验收使用回环地址 `http://127.0.0.1:3425/v1` 和模型 `codex/gpt-6.2-sol`，通过标准输入提供密钥。仅使用指定摘要的 CC0 样片，启用会实际发送文字和图片并可能计费。测试中的审美分歧使用明确的模拟确认，正式应用需要用户操作。

```sh
go test -tags sqlite_fts5 -c -o /tmp/auto-photo-workflow.test ./internal/app/jobs
# 从可信凭证管理器通过管道提供密钥，切勿将密钥作为命令行参数。
# AUTO_PHOTO_MAGPIE_PROTOCOL 可选 chat 或 responses。
AUTO_PHOTO_MAGPIE_TEST=1 AUTO_PHOTO_MAGPIE_PROTOCOL=responses \
  /tmp/auto-photo-workflow.test -test.run '^TestMagpieAcceptance$' -test.v
```
