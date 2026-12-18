# Prism 来源与许可证

Prism 按 GPL-3.0-or-later 发行，完整条款见 `LICENSE`。派生源码保留其原始许可与版权声明。

## Resin 基线

- 上游仓库：Resinat/Resin。
- 固定提交：`9b8ef8e5cf83071fbac4de29bd7187268b9cff7b`，2026-08-01。
- 原始许可：MIT，版权归 Resinat and contributors；全文保存在 `LICENSES/Resin-MIT.txt`。
- 继承范围：代理、调度、节点与订阅、探测、状态、指标、API，以及相关测试和 SQLite 迁移。
- 上游源码的对照副本不在本仓库内（`references/` 被 `.gitignore` 排除）：Prism 的应用源码位于 `cmd/prism/` 和 `internal/`，需要逐字比对时按上表的固定提交自行检出上游。

## sing-box

- 固定版本：`v1.14.2`；依赖锁定见 `go.mod` / `go.sum`，版本常量见 `internal/node/capabilities.go` 的 `SingboxVersion`。
- 原许可声明为 GPL 第 3 版或更新版本，保存在 `LICENSES/sing-box-NOTICE.txt`。
- Prism 使用独立名称，不表示与 sing-box 或其作者存在官方关联。
- WireGuard 以 sing-box 的 `wireguard` endpoint 类型使用，所需 `github.com/sagernet/wireguard-go` 直接取自模块依赖，仓库内不再保留本地替换副本。

## mihomo（已评估，未引入）

- 候选版本：`github.com/metacubex/mihomo@v1.19.31`，GPL-3.0。
- **当前不引入。** 实测代价：单独引入它会额外拉进 51 个 `github.com/metacubex/*` 平行分支模块，其中 `gvisor`、`amneziawg-go`、`utls`、`fswatch` 与 sing-box 使用的 `github.com/sagernet/*` 实现功能重叠，等于在一个进程里装入两套用户态网络栈、两套 WireGuard 和两套 TLS 指纹库；依赖图会从当前 34 个网络栈相关模块膨胀到 179 个。另外方案自身记录了 mihomo 节点只能走系统解析器，无法遵循 `PRISM_NODE_DNS_UPSTREAMS`。
- 覆盖范围窄：它唯一不可替代的收益是 SSR 存量、Snell v1–v3、kcptun 与 VLESS XHTTP 这几类。
- `with_mihomo` 构建标签的接缝保留在代码中，但该标签不属于任何默认构建。

前端依赖由 `internal/api/web/package-lock.json` 锁定。发布许可附件由生产 bundler 的模块图生成，包含实际打入 WebUI 的每个依赖版本、许可标识及其许可/版权文本；生成的逐文件 SHA-256 清单随附件提供。

## world-atlas（世界地图边界，随仓库分发）

- 交付物：`internal/api/web/public/world-110m.geo.json`，由 `npm run prep:world-map`（脚本位于 `internal/api/web/scripts/build-world-map.mjs`）生成并提交；运行时不访问任何 CDN，离线可用。
- 数据来源：`world-atlas@2.0.2` 的 `countries-110m.json`，许可 ISC，版权归 Mike Bostock；边界数据来自 Natural Earth 1:110m Cultural Vectors，属公有领域。
- 转换方式：TopoJSON 经 `topojson-client`（ISC，开发依赖）展开为 GeoJSON，按 ISO 3166-1 数字码映射出 `properties.iso`（alpha-2），并写入 `properties.name` / `properties.zh` 供提示框显示。三个无分配数字码的地区（Kosovo、Somaliland、N. Cyprus）沿用 Natural Earth 名称，不参与着色。
