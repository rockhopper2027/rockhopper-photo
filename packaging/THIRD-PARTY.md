# 第三方许可

`licenses/` 收录构建本包所用 Go 依赖的许可与声明，目录按上游模块和组件组织。对应版本见 `licenses/versions.txt`。SQLite C amalgamation 随 go-sqlite3 编译，SQLite 项目将其代码贡献至公有领域。[SQLite 公有领域声明](https://www.sqlite.org/copyright.html)

Linux 系统提供的 glibc、GTK 3、GLib、Pango、Cairo、GDK Pixbuf、图形驱动和字体由各发行版管理。带 ICC 配置的 JPEG 通过系统提供的 Little CMS 2（MIT 许可）转换至 sRGB。[Little CMS 许可](https://github.com/mm2/Little-CMS/blob/master/LICENSE)

RawTherapee CLI 是单独安装的可选组件，使用 GPL-3.0 许可。托管安装下载官方发布包，其中包含上游许可和发布资料。[RawTherapee 发布包与源码](https://github.com/RawTherapee/RawTherapee/releases/tag/5.13)
