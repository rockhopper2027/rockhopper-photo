# 第二代显影与 JPEG 交付

RawTherapee 5.13 可从 Sony ARW、已验证几何的 CFA DNG 以及 JPEG 生成工作成片。程序按授权的 SHA-256 复制原片到私有临时目录，并为该副本生成 PP3。用户目录中的原片和侧车文件保持原样。更换显影器或改动原片后，已有授权的任务会停止显影。

## 调整与画幅保护

`PlanSchema`、`DecodePlan` 和 `Plan.Validate` 分别向规划模型提供字段约束、检查输入 JSON、校验直接构造的计划。未知字段、重复字段和空值会被拒绝。显影器收到的是固定 PP3 字段和经过校验的数值。模型描述和用户提示不会写入 PP3。

| 新参数 | 范围与处理 |
| --- | --- |
| `tone` | −30 至 30，调整中间调亮度。 |
| `tint` | −25 至 25，负值向洋红、正值向绿，映射为 PP3 `Green` 0.75–1.25。指定时需同时给出 `temperature`。 |
| `vibrance` | −40 至 40，主要调整低饱和色，启用肤色保护与色相保护。 |
| `black_point`、`white_point` | 分别为 0–12% 和 88–100%。省略时使用 0% 和 100%。输入端点映射到黑、白。 |
| `curve` | 最多六个内部亮度曲线点。`x` 为 0.05–0.95，`y` 为 0.02–0.98，两者均须递增。`x` 最小间隔 0.025，单点偏移最多 0.2。曲线与黑白场在同一亮度曲线中处理。 |
| `split_toning` | 阴影和高光分别指定 0–359° 色相及 0–30% 饱和度。 |
| `denoise`、`sharpen` | 降噪 0–60，同时控制亮度和色彩降噪。锐化 0–100，使用开启光晕抑制的反遮罩锐化。 |
| `straighten` | −5 至 5°，自动填满画幅后仍须通过尺寸和边框检查。 |
| `lens_correction` | 允许自动匹配 Lensfun，校正畸变和暗角。能否生效取决于机器上的镜头数据库和照片元数据。 |

锁定画幅时禁止裁剪、水平校正和镜头校正。解锁后也不能在同一计划里混用原片坐标裁剪与水平或镜头校正。JPEG 使用 EXIF 正向尺寸进行严格校验，支持八种方向。首次 RAW 显影依据独立读取的原片尺寸，宽和高各允许增加最多 16 像素。后续修订按已验证的基准尺寸精确校验。工作成片须通过完整解码、正向尺寸、sRGB ICC、4:4:4 采样、元数据、严重洋红偏色和异常实边检查。采用版本时还有针对摄影师明确保留要求的复审流程。

恢复记录为 `autophoto-pp3-v1` 的 ARW 任务时可传入 `RenderRequest.ProfileVersion`，沿用旧映射。新任务使用 `autophoto-pp3-v2`。

## 名称与预设

`DeliveryName` 生成如 `原名 - 清透通透 - v02.jpg` 的文件名。它保留中文标签，清理路径分隔符和控制字符。调用方处理名称冲突后，可为同一版本另取新名。`PrepareDelivery` 返回待持久化的交付意图，`Publish` 原子写入并回读内容及文件身份。目标已存在时会返回冲突。

`JPEGQuality` 支持 50–100，`MaxEdge` 支持 256–16384 像素。两个选项都为零时逐字节交付经质检的 4:4:4 工作成片。仅限制长边时保持原比例，从不放大。需要写出派生 JPEG 时默认质量 95，使用 sRGB 4:2:0，并重新校验尺寸、色彩配置、像素和元数据。工作成片保留独立的内容摘要，派生交付以自己的摘要恢复和回读。

## Linux 实测

使用系统 RawTherapee CLI 5.13。CFA DNG 采用 32 位偏移的 TIFF 容器，包含单一 CFA 帧和可验证的整数默认裁剪。已复验无压缩及 JPEG 无损压缩 DNG，其他压缩、线性 DNG 和镜像 RAW 显影仍需独立验证。内嵌 JPEG 缺失时会提示没有可用快速预览。

| 真实公开 DNG 样片 | 预览及 EXIF | 正向参考尺寸 | 实际基准尺寸 | 256 像素长边交付 |
| --- | --- | --- | --- | --- |
| Pentax K-7 | 512×340，方向 1 | 4672×3104 | 4676×3114 | 256×170 |
| Leica Q (Typ 116) | 512×341，方向 1 | 6000×4000 | 6008×4008 | 256×170 |
| Ricoh GXR | 384×512，原生方向 6 | 2736×3648 | 2740×3664 | 191×256 |

三个样片均经过缩略图、快速预览、基准显影、候选调整、质检、交付和原片回读。Leica Q 的 Lensfun 校正在采样像素上产生平均每通道 20.97/255 的变化。带渐变和噪声的 JPEG 测试分别验证了其余十个新参数的像素变化。固定 5600 K 时，`tint` 从 −18 改为 +18 后，采样像素平均每通道变化 23.36/255，并向绿色移动。测试还覆盖方向 2–8、原片和侧车摘要、质量档、缩图与交付恢复。Sony α7 III 的原有 ARW 显影和交付回归也通过。像素变化用于确认参数生效，修图偏好由另行盲评衡量。

样片来自 raw.pixls.us 的 CC0 条目。下列地址可用于下载，照片文件无需放入项目。

- `K-7.DNG`，SHA-256 `f441c36678dfca4f38e25a580f4f8485d78d8067a054153bc36be71e56c92386`。[Pentax K-7](https://raw.pixls.us/getfile.php/827/nice/Pentax%20-%20K-7%20-%2012bit%20%283%3A2%29.DNG)
- `Q.DNG`，SHA-256 `f7b2a6b6d7684536511cf2db2e2bfa46fae1ad7e52214093714f35e7ca60acbf`。[Leica Q (Typ 116)](https://raw.pixls.us/getfile.php/1797/nice/Leica%20-%20Q%20%28Typ%20116%29%20-%2014bit%20%283%3A2%29.DNG)
- `GXR-portrait.DNG`，SHA-256 `219a062f3d1eb8d66c9dd6088eecf495be082cf5c81f88622eb0dd28cc893cec`。[Ricoh GXR](https://raw.pixls.us/getfile.php/2756/nice/Ricoh%20-%20GXR%20-%2012bit%20%284:3%29.DNG)

把下载的样片放进临时目录后，从仓库根目录运行。其他 DNG 样片可替换路径、正向尺寸和方向编号。设置 `AUTOPHOTO_TEST_DNG_LENS=1` 可在 Leica Q 样片上同时检查本机 Lensfun 匹配。

```sh
export AUTOPHOTO_TEST_ENGINE=/usr/bin/rawtherapee-cli
AUTOPHOTO_TEST_DNG=/tmp/GXR-portrait.DNG \
  AUTOPHOTO_TEST_DNG_WIDTH=2736 AUTOPHOTO_TEST_DNG_HEIGHT=3648 \
  AUTOPHOTO_TEST_DNG_ORIENTATION=6 \
  go test -tags sqlite_fts5 -count=1 -v ./internal/adapters/rawtherapee \
    -run 'TestRealDNG|TestRealPlanV2JPEG|TestDeliveryPreset'
```

RawTherapee 5.13 的 PP3 字段和命令行参数见[参数实现](https://github.com/RawTherapee/RawTherapee/blob/5.13/rtengine/procparams.cc)和 [RawPedia](https://rawpedia.pixls.us/command-line_options/)。
