# Auto Photo 安装指南

## Linux x86_64

基础包适用于有桌面会话的 Linux x86_64。MyGo Native 使用 GTK 3、GLib/GIO、GDK Pixbuf、Cairo 和 Pango，由系统提供这些运行库。GTK 可连接 Wayland 或 X11。中文界面建议安装 Noto Sans CJK 等中文字体。使用系统钥匙串持久保存模型凭证时，需要 `secret-tool`（例如 Debian 和 Ubuntu 的 `libsecret-tools`）、D-Bus 会话和可用的 Secret Service，例如 GNOME Keyring 或 KeePassXC 的秘密服务。

Debian 和 Ubuntu 通常可从应用商店安装 GTK 3，包名为 `libgtk-3-0` 或 `libgtk-3-0t64`。Fedora 包名为 `gtk3`，Arch Linux 为 `gtk3`。应用使用原生控件，图形运行依赖由 GTK 及其桌面依赖提供。应用内嵌带 FTS5 的 SQLite，无需安装独立数据库、浏览器运行时或 Go。

## 运行和安装

下载 `auto-photo-linux-amd64.tar.gz` 及其同名 `.sha256` 文件。安装脚本依赖 GNU coreutils 和 util-linux 的 `flock`，以普通用户执行。

```sh
sha256sum -c auto-photo-linux-amd64.tar.gz.sha256
tar -xzf auto-photo-linux-amd64.tar.gz
cd auto-photo-linux-amd64
./auto-photo
```

若要加入应用菜单，关闭已运行的窗口后执行 `./install.sh`。同一命令也可升级。安装程序放入 `${XDG_DATA_HOME:-$HOME/.local/share}/auto-photo-app`，同时在当前用户的应用菜单注册琥珀色光圈图标。可直接从应用菜单启动 Auto Photo。

第一次使用可直接导入 JPEG 或 Sony ARW。RAW 显影引擎在设置中按需探测或安装，托管 RawTherapee 下载约 130 MB，解包约 281 MB。模型连接可按需配置。

## 卸载

在解压目录运行 `./uninstall.sh`，也可运行已安装的卸载器。

```sh
"${XDG_DATA_HOME:-$HOME/.local/share}/auto-photo-app/current/uninstall.sh"
```

卸载只删除当前用户的程序、启动器及图标。图库、任务记录和托管显影器位于 `${XDG_DATA_HOME:-$HOME/.local/share}/auto-photo`。如需移除托管显影器，请在卸载前通过应用设置操作。导入的原片和已交付成片继续保存在各自原位置。

## 从源码构建

在 Linux x86_64 的同一构建环境中使用 Go 模块声明的工具链、GCC、GNU tar、gzip、GNU coreutils 和 make。

```sh
make test
make package
```

发布文件位于 `dist/auto-photo-linux-amd64.tar.gz`，配套摘要文件位于同一目录。构建脚本选择 `GOAMD64=v1`、`CGO_ENABLED=1` 及 `sqlite_fts5`，固定依赖版本、归档顺序、所有者和时间戳。默认归档时间使用 Unix epoch，也可设置相同的 `SOURCE_DATE_EPOCH` 重建。逐字节复现需要相同的 Go 模块、编译器、系统链接器和 C 运行环境。目标 Linux 的 glibc 必须提供二进制所需的符号版本，可用 `readelf --version-info auto-photo` 检查。

许可与依赖版本见发布包内的 `THIRD-PARTY.md` 和 `licenses/`。

## 使用提示

运行时需要读取带 ICC 配置的图像时，建议安装 Little CMS 2（Debian 的 `liblcms2-2`）。无法可靠转换颜色时将提示原因并阻止传图。Linux 默认走 MyGo 原生软件绘制，避免虚拟显示驱动加载 LLVM。兼容的 GPU 可在启动时显式指定 `MYGO_GPU=1`，该模式不在本次性能基线内。

1. 用「加入目录」索引本地 JPEG 和 Sony ARW。点缩略图选择，Ctrl 或 Shift 多选，双击或 Enter 查看。方向键翻片，空格切换选择，F 沉浸，Esc 返回，Z 查看原尺寸，C 切换双图对比。查看 RAW 原尺寸会先请求本地基准显影。
2. 「设置」中填写服务根地址、协议、模型和密钥，勾选角色后测试并保存。测试会向所选服务发送内置色块和测试文字，可能计费。未配置模型时，仍可离线浏览、查找和整理。
3. 选择照片，在底部输入要求后点「识别」「选片」或「修图」，也可按 Ctrl+K 发送对话并点选计划。检查范围、模型和用途后再授权。选片结果可替换首选。保护画幅在「整理与信息」中设置。识别结果可在同处按标签纠正。
4. 修图默认先试色一张。打开对比，调整要求并再试一版，或「采用此版并复审」。交付前核对数量和目录。只有通过检查且写入目录并回读成功才算交付。任务中心可暂停、重试、继续和打开旧版。待复核项需要单独决定。
5. 缺少显影器时，进入设置选择可信的本地程序，或安装托管版本。后者需选择一份 ARW 作为本地试显影样本。完成后返回任务中心继续。改动模型连接后，可在原任务中更新角色授权。

批量选片时，可在组内替换首选、单独设为必选或排除、保护画幅。将需要模型核实的具体物件或细节写在底部，点「将输入设为保留要求」。后续修订继承此前要求，更新模型后需重新核对授权。多步对话计划应按顺序执行，重新点击已提交的步骤会打开原任务。

图库里的「逐张接受建议标签」对每张照片使用它自己的建议，跳过没有待审核建议的项。聊天点名时可写 `相册「旅行」`、`「山间 日出.ARW」`、`结果 #3` 或当前范围内的 `第 2 张`。

相机内设置的 16:9 等裁切可能只作用于预览。全画幅保护以可信的 RAW 有效区域为准，部分相机的显影尺寸会与内嵌预览不同。无法确认有效区域时，应用会阻止显影并保留原片。
