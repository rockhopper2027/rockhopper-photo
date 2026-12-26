# 显示与上传的 JPEG 色彩

应用从 JPEG 的 APP2 标记中按序拼接 ICC 配置，支持分段配置。对于 Sony ARW，使用当前被选中相机内嵌 JPEG 自己携带的配置。对比时打开的 RawTherapee 成片也走同一解码路径。

- 带有效 ICC 配置的预览通过系统 `liblcms2.so.2` 转为 8 位 sRGB。转换采用相对比色意图及黑点补偿，在缩放和方向调整之前进行。支持 JPEG 解码器输出的 RGB、灰度和 CMYK，要求像素格式与 ICC 配置的输入色彩空间匹配。
- 普通无 ICC 的 RGB 或灰度 JPEG 按 sRGB 解释。无 ICC 的 CMYK、无效 ICC 或 Little CMS 不可用时，本地允许查看，并标记色彩不可靠。上传前遇到同样的失败会阻止上传。
- 上传重新编码为 sRGB 像素的 JPEG，清除原文件的 ICC、EXIF、IPTC 和 XMP 等元数据。图像尺寸、有效 JPEG 数据结尾和应用元数据标记都会再次检查。显影后保存到导出目录的原始成片仍带有指定的 RawTherapee sRGB ICC。
- 预览缓存包含 ICC 处理版本和 Little CMS 版本或可用性，避免复用早期未转换的数据。

## 依赖和适用范围

Linux x86_64 和 arm64 运行时通过动态加载使用 Little CMS 2，系统可提供 `liblcms2.so.2`。未配备该库的环境仍可浏览普通 RGB JPEG。转换只解决源配置到 sRGB 的映射。显示器校准、显示器 ICC、广色域输出、HDR 和印刷软打样超出当前验证范围。无标签文件的原始色彩空间无法通过程序确认。当前读取标准 JPEG 首个扫描前的 ICC APP2 标记，单个完整配置限 4 MiB。

## 回归验证

运行 `go test -v ./internal/adapters/media`。合成 JPEG 插入两个 RawTherapee CC0 配置作为样片，覆盖 ICC 分段乱序、两种预览大小、上传重新编码、配置损坏及缺少色彩引擎。RTv4_sRGB 的参考像素 `(180, 110, 50)` 转换后保持相同数值，RTv4_Rec2020 的同值参考像素转为 `(213, 97, 28)`。JPEG 编码允许小幅舍入误差。这里验证了像素转换和上传流程。物理显示器的颜色准确度需要另外测量。

上游资料可查阅 [Little CMS API](https://www.littlecms.com/LittleCMS2.18%20API.pdf) 和 [RawTherapee 5.13](https://www.rawtherapee.com/downloads/5.13/)。
