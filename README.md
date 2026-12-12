# opentool-kit

OpenTools 的工具集合。这里存放所有符合 OpenTools 插件协议的独立工具，
框架仓库 [OpenTools](https://github.com/cn-maul/OpenTools) 只保留宿主本身。

## 结构

```text
tools/<name>/            工具实现，实现 tool.Tool 接口
cmd/plugins/<name>/      pluginproto.Serve(...) 可执行入口
cmd/store-sign/           Ed25519 发布者密钥与商店签名工具
tools/plugins.json       插件清单：源目录名、产物名、作者、主页
publish-store.ps1        编译全部插件 → 打包 ZIP → 生成 catalog.json → 可选上传 Gitee
```

工具只依赖框架的 `sdk/tool`、`sdk/tool/pluginproto` 与
`sdk/tool/host`，不导入宿主的 `internal/*`，因此可以单独构建、单独发布，
也可以被任意 OpenTools 宿主安装。

## 开发文档

- [工具开发指南](https://github.com/cn-maul/OpenTools/blob/main/docs/plugin-development.md)
  —— 最小工具、Schema、结果布局、宿主服务、本地自测与发布清单；
- [插件架构与协议](https://github.com/cn-maul/OpenTools/blob/main/docs/plugin-architecture.md)
  —— 分层边界、JSON-RPC 时序、能力协商、取消与安装事务。

两份文档都以框架源码为准；本仓库只负责工具实现与打包。

## 依赖框架

工具只依赖独立的契约模块 `github.com/cn-maul/OpenTools/sdk`，不依赖框架的
`internal/*`，也不依赖桌面或数据库代码。框架改界面、任务调度或商店逻辑时，
这里不需要改任何一行。

`go.mod` 目前用 `replace` 指向同级框架目录里的 SDK：

```text
replace github.com/cn-maul/OpenTools/sdk => ../OpenTools/sdk
```

发布前把它换成带标签的版本即可（`require github.com/cn-maul/OpenTools/sdk v0.4.0`），
别人 clone 本仓库后不需要同时放一份框架源码。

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

### 本地签名商店

当前 OpenTools 框架要求安装包带 Ed25519 侧签名。`publish-store.ps1` 会自动：

1. 在 `.publisher/ed25519.key` 创建或复用发布者私钥；
2. 将目录升级为 `schemaVersion: 2` 并生成 `catalog.json.sig`；
3. 为每个 ZIP 生成同名 `.sig`；
4. 输出发布者名称与公钥指纹，供首次安装确认。

`.publisher/` 已加入 `.gitignore`，私钥不会提交。请妥善备份该文件；发布者更换密钥后，
旧宿主会按 TOFU 规则拒绝新密钥。

只生成本地签名商店、不上传 Gitee：

```powershell
.\publish-store.ps1 -SkipUpload
```

本地签名绑定 `store\catalog.json` 和 `store\packages\*.zip` 的绝对路径。移动目录后需重新运行
脚本生成签名。上传 Gitee 时脚本会按线上 raw URL 重新签名，并一并上传所有 `.sig` 文件。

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
`sdk/tool/host` 的类型化封装调用；不要自己实现 UAC 或密钥存储。完整示例
见开发指南的「宿主服务」一节。

## 表达准则

工具界面由宿主原生渲染，**界面负责表达，文字只负责兜底**。写结果时优先用
颜色、图标、位置和组件，而不是解释性段落：

- 状态、分类用 `status-grid` + `Tone` + 图例，不要写"绿色表示在线"；
- 同构数据用 `table`，靠列名表达含义，不要复述列的含义；
- 比例用 `meter`，少量键值用 `facts`，需要用户注意才用 `notice`；
- 输入区字段标题用名词，描述放 tooltip，示例放 placeholder；
- 没有实际分支的选项直接删掉，不要为了显得丰富而保留；
- 耗时任务先把骨架发布出去，再用同一个分区 ID 流式替换，让用户看到进展
  而不是"正在扫描，请稍候"。

完整说明见框架仓库
[工具开发指南](https://github.com/cn-maul/OpenTools/blob/main/docs/plugin-development.md)
的「表达准则」一节。

结果页尽量用组件说话：卡片（`tiles`）放关键指标，密集网格（`grid`）放
成组的键值，占用比例贴在数字下面（`Fact.Meter`），状态格子
（`status-grid`）表示在线与否。

## 现有工具

| 工具 ID | 名称 | 版本 | 分类 |
|---|---|---|---|
| `network.dns-switcher` | DNS 测速 | 1.4.0 | 网络工具 |
| `network.lan-addresses` | 局域网可用 IP | 1.4.0 | 网络工具 |
| `system.inventory` | 系统配置 | 1.7.0 | 系统工具 |
