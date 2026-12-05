# 组件与许可

归档工坊自身的 MIT 许可见 LICENSE。包内的 licenses 目录包含构建所用的 Go 运行时、Go 模块及前端组件的许可和版权声明。build-info.txt 列出后端二进制的 SHA-256、编译器和链接模块的精确版本，前端版本固定在源码的 package-lock.json 中。

- [TOS App Kit](https://github.com/LuYifei2011/tos-app-kit) 的 0.3.2 版提供平台会话校验、共享目录查询、systemd socket 接入，以及界面的 TosAppShell 和桌面主题读取。目录文件描述符访问、元数据格式和安装钩子参考同一作者的 [Symbolic Link Manager](https://github.com/LuYifei2011/tos-symbolic-link-manager) 和 [Checksum Tool](https://github.com/LuYifei2011/tos-checksum-tool)。这些项目使用 MIT 许可。
- [7-Zip 26.06](https://github.com/ip7z/7zip/releases/tag/26.06)，Copyright (C) 1999–2026 Igor Pavlov。随包提供未经修改的 Linux 静态程序 7zzs，独立运行。[对应版本源码](https://github.com/ip7z/7zip/tree/26.06)及构建说明由上游提供。适用 GNU LGPL 2.1 或更新版本，部分代码另有 unRAR 限制或 BSD 许可。随包附上原版声明 licenses/7-Zip.txt 和 licenses/LGPL-2.1.txt。
- [Go](https://go.dev/) 标准库、[sevenzip](https://github.com/unxed/sevenzip)、[rardecode](https://github.com/nwaples/rardecode)、[zip](https://github.com/yeka/zip) 及其依赖提供底层格式、编解码和加密功能。Go 模块的源码位置与版本可按 go.mod 和 go.sum 查阅。各模块许可见 licenses/go 下与模块路径同名的目录。
- [Vue](https://vuejs.org/) 使用 MIT 许可。[Lucide](https://lucide.dev/) 图标使用 ISC 许可，部分来自 MIT 许可的 Feather。版权与图标对应说明见安装包 licenses/lucide-vue.txt。
- 前端构建用 Vite 和 Vue 插件，设备上无需安装 Node.js。本应用与 TerraMaster 没有隶属关系。TOS 是 TerraMaster 的产品。
