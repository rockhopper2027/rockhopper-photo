# Auto Photo v0.6 候选版 · 摄影工作流与验收

2026-12-26，Linux x86_64。以[已确认的增量需求](ROADMAP.md)为范围。功能已集成到同一客户端，保留 v0.3 历史数据与评测。实际操作见[安装指南](INSTALL.md#使用提示)。

## 从拍摄到交片

| 阶段 | 用户可以完成的操作 | 验证位置 |
| --- | --- | --- |
| v0.4 图库与选片 | 跨页选图、仅看已选、连续翻片、打星、必选、排除、自动前进、撤销、替换同组首选 | [原生界面测试](../internal/ui/workflow_test.go)、[选片回归](../internal/app/jobs/scenes_test.go) |
| v0.4 创作空间 | 胶片栏、按住 B、拖动分割线、同步原尺寸比较、切换历史、单张和整组修订 | [创作空间](../internal/ui/studio.go)、[端到端旅程](../internal/ui/journey_test.go) |
| v0.4 授权与复审 | 指定轮数、到期或撤销后重新授权、校验基准、本人检查、专项确认、按版本防覆盖交付 | [修订与发布测试](../internal/app/jobs/revision_workflow_test.go) |
| v0.5 智能初筛 | 独立离线初筛、分场景比较、长连拍复选和同组对照 | [场景处理](../internal/app/jobs/scenes.go) |
| v0.5 图库与上手 | 首次向导、可选递归、RAW 与 JPEG 合并、缩略图大小、摄影信息、直方图、分层检索 | [图库测试](../internal/adapters/catalog/library_features_test.go)、[检索复验](../qa/study/replay_test.go) |
| v0.5 修图 | 六种方向、三档强度、三种代表图试色、组照一致性复审、JPEG 输入、第二代参数 | [显影与真实样片](RENDERING-V2.md)、[组照风格](../internal/app/jobs/development.go) |
| v0.6 偏好与组织 | 本地采用和拒绝记录、可清除的偏好摘要、参考图色彩统计、动态相册、日期和事件 | [偏好与参考图](../internal/app/style.go)、[动态查询](../internal/adapters/catalog/smart.go) |
| v0.6 格式、交付与费用 | 单帧 CFA DNG、三种 JPEG 预设、混合版本清单、请求与费用统计、预算前置检查 | [交付](../internal/app/jobs/delivery.go)、[并发预算测试](../internal/adapters/modelapi/meter_test.go) |

## 实现决定

- 图库每页 240 张，按照片 ID 保存跨页选择和排序。选中全部匹配时使用查询全量结果。切换查询清空选择，已派发任务保留独立快照。单个任务上限 10,000 张。
- 本地初筛比较长边 192 像素预览的 8×8 亮度分区、相邻像素变化和亮暗端占比。按拍摄时间排序后在前 48 帧中寻找相似画面。3 秒内放宽相似阈值，间隔超过 2 分钟分开，缺少时间时按相似度判断。每次模型比较最多 12 张，长连拍中同一场景、同组名的分段首选再比较。旧任务按原批次隔离同名组。初筛提示可能误判夜景、虚化和雪景，用户可随时纠正。
- 图库事件与连拍使用不同时间尺度。同目录拍摄间隔超过 2 小时开始下一事件，按本机时区显示最近 24 个日期和 24 个事件。缺少拍摄时间的文件仍在图库。相似与补充结果均不绕过名单确认。
- 采用版本由任务、照片、渲染尝试和摘要共同标识。基准复用检查原片修订、引擎版本与摘要、参数映射版本和工作文件。跨任务交付清单中每张照片只能有一个版本，汇集后再次校验。引擎映射兼容既有 v1 ARW 任务。
- 授权默认一次，可增加 1–5 轮，界面有效期 2 小时。服务在发送前再次校验原片、接收方和授权。三种试色相互独立，各自确认。参考照片仅作为色彩参考时只发送统计摘要。已采用的组照代表图会按授权用途提供参数及复审预览。
- 偏好采用各风格的采用和拒绝次数，用户可编辑明文偏好。参考图使用亮度分位数、平均饱和度和三段 RGB 均值。两者都只影响规划，不能保证精确复刻参考风格。
- 请求在 HTTP 发送前按用户填写的统一单价预扣，持久化成功才发送。失败与未知结果也计入，未定价请求单列。预算限制的是本地累计估算值，无法约束服务商按 token 等方式计算的实际账单。

## 本次验收

[实引擎测试摘要](measurements/v0.6/local.txt)覆盖 Sony α7 III ARW、竖向 Ricoh GXR DNG、JPEG、两种模型协议、批任务中断恢复和防覆盖发布。原生旅程用 MyGo 测试窗口与真实 RawTherapee，通过本地模拟模型完成找图、选片、试色、修订、专项检查、采用和交付。另有 [Go 竞态回归](measurements/v0.6/race.txt)。go vet 通过。未调用真实收费模型。

**500 张旅行工作流演练。** 独立界面测试覆盖三页选择。服务测试用同一样片的 500 个文件名和 30 组人为设置的拍摄时间，模拟模型逐段推荐，使用真实显影器生成 30 张候选。单独修订 2 张后汇集 30 张，逐个比对所选版本、成片回执与摘要，并核对原片。此次服务演练耗时 14.49 秒。不可用这个耗时估计处理 500 份独立 RAW 或真实模型响应的时间。

**搜索复验。** 使用 [Color 24 旧识别记录](measurements/v0.6/search.txt)，6 个检索词的明确结果前十项与原始记录一致。夜景明确命中 0 张，补充显示 4 张证据不足的照片。按明确结果计算的零返回仍为 1/6，未达到 5% 目标。补充照片未计作命中。

**质量指标。** [Color 24 双模型解盲](EVALUATION.md)是原版基线。新版实际首次试色时间、真人选片采纳率、自动复核率、候选偏好率以及更大样本的检索遗漏率尚未测量。在同范围有效授权内，单张直接修订无需再次确认图片发送。测试中的跨页丢选、改写原片及历史成片覆盖均为 0。上述验证支持候选版试用，不能据此宣称新版审美目标达标。

## 复验

从项目根目录执行以下命令。第二组使用本机授权样片，尺寸与方向须匹配指定样本。DNG 来源和摘要见[显影记录](RENDERING-V2.md)。

```sh
go vet -tags sqlite_fts5 ./...
go test -race -count=1 -tags sqlite_fts5 ./...
AUTOPHOTO_COLOR24_DB="$PWD/dist/Color24-workspace/library.db" \
  go test -tags sqlite_fts5 -count=1 -v ./qa/study -run TestReplayColor24

AUTOPHOTO_TEST_ENGINE=/usr/bin/rawtherapee-cli \
AUTOPHOTO_TEST_ARW=/path/to/a7m3.ARW AUTOPHOTO_TEST_WIDTH=6000 AUTOPHOTO_TEST_HEIGHT=4000 \
AUTOPHOTO_TEST_DNG=/path/to/GXR-portrait.DNG AUTOPHOTO_TEST_DNG_WIDTH=2736 \
AUTOPHOTO_TEST_DNG_HEIGHT=3648 AUTOPHOTO_TEST_DNG_ORIENTATION=6 \
  go test -tags sqlite_fts5 -timeout 15m -count=1 -v ./...
```

## 本地交付

Linux x86_64 压缩包 7,261,422 字节，SHA-256 为 `0d71094759914b09b2502c4f04f604af0eeaab5ad5407db2fa292780ba225e1b`。已验证摘要、解压、隔离安装、程序帮助入口和卸载。安装包不含模型密钥、图库、样片或显影器。
