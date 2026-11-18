# opentool-kit

OpenTools 的工具集合。这里存放所有符合 OpenTools 插件协议的独立工具，
框架仓库 [OpenTools](https://github.com/cn-maul/OpenTools) 只保留宿主本身。

## 结构

```text
tools/<name>/            工具实现，实现 tool.Tool 接口
cmd/plugins/<name>/      pluginproto.Serve(...) 可执行入口
tools/plugins.json       插件清单：源目录名、产物名、作者、主页
publish-store.ps1        编译全部插件 → 打包 ZIP → 生成 catalog.json → 可选上传 Gitee
```

工具只依赖框架的 `pkg/tool`、`pkg/tool/pluginproto` 与
`pkg/tool/host`，不导入宿主的 `internal/*`，因此可以单独构建、单独发布，
也可以被任意 OpenTools 宿主安装。

## 开发文档

- [工具开发指南](https://github.com/cn-maul/OpenTools/blob/main/docs/plugin-development.md)
  —— 最小工具、Schema、结果布局、宿主服务、本地自测与发布清单；
- [插件架构与协议](https://github.com/cn-maul/OpenTools/blob/main/docs/plugin-architecture.md)
  —— 分层边界、JSON-RPC 时序、能力协商、取消与安装事务。

两份文档都以框架源码为准；本仓库只负责工具实现与打包。

## 依赖框架

`go.mod` 通过 `replace` 指向同级目录下的框架源码：

```text
replace github.com/cn-maul/OpenTools => ../OpenTools
```

发布前把它换成真实版本号即可（`require github.com/cn-maul/OpenTools v0.3.3`），
这样别人 clone 本仓库不需要同时放一份框架源码。

## 构建与发布

```powershell
# 只生成本地商店，不上传
.\publish-store.ps1 -SkipUpload

# 上传到 Gitee 工具商店
$env:OPENTOOLS_GITEE_TOKEN = "<token>"
.\publish-store.ps1
```

产物在 `build\plugins\`（可执行文件）与 `store\`（`catalog.json` + `packages\*.zip`）。
`catalog.json` 里的 `downloadUrl` 是相对路径，宿主会相对目录地址解析。

框架侧的 `build.ps1` 默认会读取同级 `opentool-kit` 的插件清单，把工具一并打进
安装目录；只想验证框架时用 `.\build.ps1 -CoreOnly`。

## 新增一个工具

1. 在 `tools\<name>` 实现 `tool.Tool`，版本常量写成 `const version = "x.y.z"`；
2. 在 `cmd\plugins\<name>` 加 `pluginproto.Serve(<pkg>.New())`；
3. 在 `tools\plugins.json` 增加一条 `name` / `output` / `author` / `homepage`；
4. 运行 `.\publish-store.ps1 -SkipUpload` 验证，再上传。

工具的 `Definition` 里可以声明 `Layout: "tabs"`，让宿主把多个结果分区放进
标签页而不是纵向堆叠；不声明则保持默认堆叠布局。图标用
`Icon: "svg:<path>|<path>"` 自带，宿主不做任何工具映射。

需要密钥、原生对话框或提权时，在 `Requires` 中声明对应能力，并用
`pkg/tool/host` 的类型化封装调用；不要自己实现 UAC 或密钥存储。完整示例
见开发指南的「宿主服务」一节。

## 现有工具

| 工具 ID | 名称 | 版本 | 分类 |
|---|---|---|---|
| `network.dns-switcher` | DNS 测速 | 1.3.1 | 网络工具 |
| `network.lan-addresses` | 局域网扫描 | 1.3.0 | 网络工具 |
| `system.inventory` | 系统配置 | 1.3.0 | 系统工具 |
| `hardware.printers` | 打印机检测 | 1.2.0 | 系统工具 |
| `system.crash-diagnostics` | 蓝屏与重启诊断 | 1.0.0 | 系统工具 |
| `document.govdoc-format` | 公文排版 | 1.1.0 | 文档工具 |
