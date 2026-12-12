# TOS 平台接入与构建

## 设备上怎么启用

- 在 TOS 7 应用中心手动安装与设备架构对应的 Deb，再点击启用。安装脚本等待 TOS 创建专用应用账号。若首次安装后提示账号尚未就绪，等应用中心安装完成，再启用一次。
- 用管理员在应用中心给测试用户授予「归档工坊」使用权限。用测试用户在 **TOS 系统文件管理器**确认能读到待处理的文件，并能在选定目标目录创建、上传、下载和重命名。业务服务无需共享目录 ACL 或卷挂载写权限，不要把服务账号加入管理员组。
- 浏览器登录同一台 TNAS 的 TOS 桌面后，从桌面进入应用。生产环境只有平台代理入口。NAS 上不开放独立的 TCP 端口，也不要求用户输入密码或另配密钥。请先按[人工验收 A](ACCEPTANCE.md)验证读写。

## 数据访问

TOS 托管静态资源。应用采用 TOS App Kit 的标题栏，在右上角为 TOS 桌面的窗口控件保留位置。浏览器向同源的 `/v2/proxy/archive-manager/api/` 发起请求，由网关检查应用使用权限。systemd 接管 `/var/api/archive-manager.sock`，单元请求权限 0660。应用只从 systemd 接收监听描述符。需在设备上核对实际 socket 归属和权限，尤其在调整应用授权后。

所有业务请求都检查来源、会话、CSRF 并向本机文件服务重新验证登录，包括查询和领取任务结果。任务属于创建时的登录会话。运行中的任务和监控在内存中使用该会话的凭据，平台请求只发往固定地址 `http://127.0.0.1:8181/v2/fileManage/`，不跟随重定向，不使用环境代理。当前会话失效后，下一次平台操作会被拒绝。后台任务无法保证立即感知单独撤销的应用使用权限。撤权前应先停止任务，必要时停用应用。撤销文件权限也不能收回已经读入、预览或下载的内容。

### 从 NAS 读取

1. TOS App Kit 用 `homeList` 列出当前账号能访问的内部共享目录，`folderInfoAll` 逐级复核目录和文件，`list` 处理分页。路径限于平台返回的 `/VolumeN/<共享目录>` 或 `/VolumeN/homes/<用户>`。固件以 `/home/<用户>` 返回的个人目录暂不列出。卷根、系统目录、回收站和平台标记的链接不提供访问。
2. `fileDownload?paths=...` 将单个文件流式写入应用私有任务目录，检查字节数和传输前后的属性。重新执行提取时另核对包及分卷的摘要。
3. 如果当前 TOS 用户无权下载，服务终止该项操作，不会尝试用服务账号直接打开同路径文件。

### 写回 NAS

1. 检查新目录名和目标目录的现有项目。通过 `CreateFolder` 在目标创建随机名称的隐藏目录 `.archive-manager-…`。
2. 在暂存目录逐层创建子目录和空文件。非空文件通过 `upload/check` 和 `upload` 分块上传，指定遇到冲突跳过。每个文件上传后重新下载，核对大小和 SHA-256。校验会增加本机读写量。
3. 上传全部成功后，再查目标重名。通过 `folderRename` 将暂存目录改为手动指定或监控自动生成的名称，并复查新目录。应用内此步骤串行执行。TOS 未承诺针对其他客户端的原子不覆盖，请避免其他程序同时改动这些路径。
4. 写操作返回异常、断线或服务重启后，不自动重试、删除或覆盖。在系统文件管理器打开「显示隐藏文件」，检查目标及报错中的暂存目录。确认任务结束、核对内容后，仅删除此次产生且不再需要的暂存目录。隐藏名称不控制可见性，暂存目录和成品都受所选共享目录权限约束。若源文件私密，应选择仅授权人员可见的目标目录。

### 目录监控

两种监控都会用当前用户的 TOS 文件 API 扫描目录、读取内容和写回结果。关闭窗口后，可用同一会话重新打开「目录监控」查看状态。监控归档扫描来源及子目录，在目录稳定后生成完整快照。监控解压只看来源目录第一层，按组跟踪首卷和其他分卷。连续两次扫描的名称、大小及修改时间相同才处理。关闭「同时处理已有压缩包」时，第一次扫描只记录状态。

- 监控解压会保留原包。检查最近的处理记录，在保存位置下按结果中的目录名查找文件。查看失败项时，先确认分卷齐全、格式受支持。需要密码或旧 ZIP 编码有歧义时，用「浏览与提取」手动处理。
- 监控目录读取失败、写回或重命名失败时，先检查当前会话、共享目录权限及磁盘空间。停止的监控需要重新创建。重建时勾选「同时处理已有压缩包」可能再次解压同一份文件，成品会另占空间。

### 兼容性依据

[官方文件 API](https://help.terra-master.com/cn/developer/api/details) 列出了目录查询、创建、重命名和分块上传。我们也对照了 TOS 文件管理器公开的静态脚本（版本参数 `1793859399926`）和 [CAD Viewer 的单文件下载实现](https://github.com/le3gold/tos-cadviewer/blob/HEAD/bin/le3gold-cadviewer)。

- 下载单个文件沿用 `fileDownload` 的 `paths` 参数。无需在数据库或文件中保存下载票据。
- 发送每个 5 MiB 分块前先查 `upload/check`。用 CRC32-IEEE 校验分块，末块附全文件 CRC32。冲突策略为 `3`（跳过），关闭自动创建上级目录。文件序号的官方示例从 0 开始，此版本按桌面客户端从 1 开始。应用内已有任务列表，单文件上传关闭 TOS 任务中心。
- 桌面参数可通过以下公开静态资源摘要复核。接口模拟测试和阅读桌面代码不能替代真实账号、固件与最终安装包的读写测试。

| 文件管理器资源 | SHA-256 |
| --- | --- |
| `/fileManage/index/js/app.js` | `088ad12dece987d547fa86c7631f11e91f515a68bb597b2fa429704c7cfbeda5` |
| `/fileManage/index/js/chunk.9898.js` | `c94be9a94f68651d767362c3a6824b8aa20f4bdfc84dcc4d35024769d1c96221` |
| `/fileManage/index/js/chunk-vendors.js` | `d36909d259e517139b94ba245178ecd8bb2930741c9e9125024de765b2344685` |

### 安装目录

专用服务账号与组均为 `archive-manager`。安装钩子设置应用专用数据目录的组权限，业务服务不以 root 启动。应用继承 systemd 通过 `archive-manager.socket` 建立的监听描述符，不自行在 `/var/api` 创建文件。服务的系统目录只读，唯一声明的可写路径是 `/usr/local/archive-manager/data`。服务在其中创建自己所有的 `work` 目录，权限 0700，用作压缩处理、预览和下载的临时工作区。任务可能同时占用原包、展开内容及输出包的空间，安装卷与输出卷都应留足空间。重新启动会清理遗留的 `work/job-*`。卸载钩子清理应用安装目录中的临时数据和界面，保留 NAS 共享中的成品和待核对目录。

## 排查

| 现象 | 建议 |
| --- | --- |
| 会话或访问被拒绝 | 在 TOS 重新登录，从桌面重开。请管理员核对应用授权和共享目录权限。 |
| 系统文件管理器能看到文件，应用却看不到 | 核对实际路径是否为内部共享目录，以及是否为链接、挂载别名或个人目录。 |
| 服务未启动 | 管理员检查 `systemctl status archive-manager.service archive-manager.socket`、`journalctl -u archive-manager -n 50`。核对应用账号存在、业务进程非 root、应用数据目录可写。 |
| 上传失败或大小、摘要不一致 | 记录 TOS 固件、失败操作和代码，检查目标空间和用户权限。先保留现场，勿上传 Cookie、CSRF、密码、私人文件或未脱敏日志。 |

## 开发与打包

在项目根目录使用 Go 1.27.4、Node.js 24、npm、Python 3.10+、ar 和 Bash。设备运行时不依赖这些构建工具。构建前将 [7-Zip 26.06](https://github.com/ip7z/7zip/releases/tag/26.06) 的 Linux 原包 `7z2606-linux-x64.tar.xz` 和 `7z2606-linux-arm64.tar.xz` 放入项目的 `.cache/`，也可复用工作区 `cli/.cache` 内按摘要命名的文件。构建与验包脚本依据 `packaging/7zip.json` 检查原包、解出的 7zzs、架构、执行权限和许可。无需在 TNAS 上安装 CLI 应用。

本地开发和 Go 测试在 macOS 需要 Homebrew 的 `7zz`。Linux 使用固定路径 `/usr/local/archive-manager/bin/7zzs`，建议按下方步骤在容器内测试。前端使用 TOS App Kit 的 GitHub Release 包。先核对 package-lock.json 中的远程依赖地址和完整性摘要，再允许 npm 按锁文件安装。

```sh
npm ci --allow-remote=all
go mod download
npm run build
mkdir -p .cache/example
go run ./server --files-root .cache/example --port 18948
```

打开 [本地测试入口](http://127.0.0.1:18948)。该模式没有 TOS 登录，只供本机测试。把测试文件放进指定目录，它会映射到虚拟共享根 `/Volume1/ArchiveOutput`。本地测试独立使用操作系统读写、原子禁止覆盖和符号链接检查，无法验证设备上的平台协议、授权和重命名行为。

```sh
go test -race ./...
go vet ./...
python3 scripts/build-package.py
python3 scripts/verify-package.py build/archive-manager_1.1.0_*.deb
```

在有 Chrome 和 `playwright-core` 的本机，可设置 `NODE_PATH` 指向包含该依赖的 `node_modules` 目录，再测试桌面窗口和真实的本地读写。后一个脚本创建临时目录、启动随机本地端口的开发服务，校验同名文件去向、批量打包与监控目录隔离，结束时清理本次样本。

```sh
python3 scripts/acceptance-kit.py
node scripts/smoke-window.cjs
node scripts/smoke-selection.cjs
```

构建脚本生成两种架构的完整 Deb、包内版本记录与许可、`build/SHA256SUMS`。静态验包检查 Deb 元数据、ELF 架构、摘要、服务身份、图标和页面资源。发布前还应运行[官方自检工具](https://github.com/terramaster-tos/tos-app-pkg-tools/tree/main/TOSAppSelfTestingTool)的 `-c`，并在每种架构的 TNAS 上手装最终包。安装包的帮助入口指向项目仓库。应用内可离线查看使用说明和隐私政策。

### 在隔离的 Linux 容器检查包内程序

准备本机可运行、含 Python 3 和 dpkg 的 Linux 镜像，按实际情况替换下面的镜像名。无网络容器用临时目录模拟服务安装路径，进程 UID 为 65534。脚本传入 Unix socket、模拟文件 API，在生产模式下检查拒绝匿名请求、打开中文路径的 ZIP、领取结果和退出，并以包内程序生成和校验 9 级加密的 ZIP 与 7z。不会安装到宿主系统。此测试不覆盖真实 TOS 网关、安装钩子或 systemd 的服务沙箱。

```sh
for arch in amd64 arm64; do
  docker run --rm --platform linux/$arch --network none --user 65534:65534 \
    --tmpfs /usr/local/archive-manager:exec,uid=65534,gid=65534 \
    -v "$PWD/build/archive-manager_1.1.0_$arch.deb:/pkg.deb:ro" \
    -v "$PWD/scripts/smoke-linux.py:/test.py:ro" \
    --entrypoint /bin/sh tos-cli-accept:$arch -ec '
      dpkg-deb -x /pkg.deb /tmp/pkg
      cp -r /tmp/pkg/usr/local/archive-manager/bin /usr/local/archive-manager
      python3 /test.py
    ' || exit 1
done
```

### 桌面窗口

与校验和工具、批量重命名共用 TOS App Kit 的 TosAppShell。标题栏高 41 px，右侧预留 180 px。导航和任务位于内容区，弹窗顶部也避开窗口拖动区。主题取自 TOS 的 themeMode Cookie，缺失时跟随浏览器。

安装 Chrome 和 playwright-core 后，可对构建结果运行 `node scripts/smoke-window.cjs`。如果 playwright-core 只装在另一目录，请将 NODE_PATH 设为对应的 node_modules。脚本用父窗口拦截标题区域的鼠标事件，在桌面、短窗口和窄窗口点击导航及对话框按钮，不访问 NAS。
