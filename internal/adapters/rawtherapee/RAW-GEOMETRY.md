# Sony ARW 的画幅基准

图库和相机内嵌预览仍显示 EXIF 尺寸。相机选择 16:9 时，EXIF 可能记录机内裁剪后的尺寸，ARW 仍保留完整感光区域。显影质检调用 `media.RAWDimensions` 取得按 EXIF 方向旋转后的 RAW 参考尺寸。

应用优先读取 Sony CFA 原始图像目录的 `DefaultCropSize`，并确认默认裁剪原点与尺寸在 RAW 存储框内。旧机型无此字段时，要求 EXIF 两轴与原始 CFA 存储框独立吻合，允许每轴最多 64 像素的存储对齐差异。64 像素仅用于交叉验证旧文件的输入元数据。首次显影仍需逐轴落在可信参考尺寸的 +0 至 +16 像素内。后续候选以通过质检的基准版为参考，裁剪结果必须精确符合指定尺寸。

部分经过确认的模式需要单独参考：

- ILCE-7M2 的 6048×4024 完整存储框，使用 Sony 公布的全画幅有效参考 6000×4000。该规则支持无默认裁剪标签的机内 16:9 文件。[Sony ILCE-7M2 规格](https://www.sony.com/electronics/support/e-mount-body/ilce-7m2/specifications)
- ILCE-7R 的 7392×4920 压缩帧，5.13 的两个 RAW 解码路径均移除 30 列，Bayer 显影再移除每边 4 像素，参考尺寸为 7354×4912。[LibRaw 尺寸识别](https://github.com/RawTherapee/RawTherapee/blob/5.13/rtengine/libraw/src/metadata/identify.cpp#L3086) [dcraw 尺寸识别](https://github.com/RawTherapee/RawTherapee/blob/5.13/rtengine/dcraw.cc#L11094) [Bayer 输出尺寸](https://github.com/RawTherapee/RawTherapee/blob/5.13/rtengine/rawimagesource.cc#L1136)
- ILCE-7RM5 的 9728×6656 无损压缩帧，5.13 的 LibRaw 选择 9566×6374，机型常量限制至 9564×6374，Bayer 显影再去除每边 4 像素后参考尺寸为 9556×6366。[LibRaw 尺寸识别](https://github.com/RawTherapee/RawTherapee/blob/5.13/rtengine/libraw/src/metadata/identify.cpp#L2995) [RawTherapee 机型常量](https://github.com/RawTherapee/RawTherapee/blob/5.13/rtengine/camconst.json#L3303)

缺少可佐证的元数据或遇到无法确认的机型、存储模式时，图库仍可查看预览，显影报告无法确认 RAW 有效尺寸。机内裁剪仅用于预览版；全有效区显影不会自动重现机内裁剪。

## 实测

使用 RawTherapee 5.13，在隔离临时目录中对 24 张 Sony ARW 中性显影，逐张使用独立参考尺寸运行当前完整质检，24 张均通过。另验证以下三个案例：

| 样片与机型 | 已旋转的机内 EXIF | 参考尺寸 | 5.13 输出 |
| --- | ---: | ---: | ---: |
| 43154，ILCE-7M2 | 3376×6000 | 4000×6000 | 4016×6016 |
| 55149，ILCE-7CM2 | 7008×3944 | 7008×4672 | 7020×4680 |
| 60896，ILCE-7M5 | 7008×4672 | 7008×4672 | 7024×4680 |

三张输出的像素方向与参考一致，均通过边缘填充异常检测。实测 ICC 均为 RTv4_sRGB，输出为 8 位 JPEG 4:4:4。公开 Sony a7 III 压缩样片得到 6000×4000 参考，本地只读 Sony a7R III 雪景样片得到 7952×5304 参考。
