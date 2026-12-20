---
name: cumtb-search
description: "在中国矿业大学(北京)校园网 VPN 环境下检索万方/知网论文和专利、抓取摘要、导出 CSV/JSON、下载知网论文 PDF 的命令行工具。当用户要在矿大 VPN 下检索万方或知网、查论文/专利、抓取摘要、批量下载论文 PDF 时使用。触发词：矿大检索、万方、知网、CNKI、VPN 检索文献、抓取摘要、下载论文 PDF、cumtb-search。"
---

# cumtb-search 使用指南

一个 Go 编写的命令行工具，在校园网 VPN 环境下通过浏览器自动化检索 **万方 / 知网** 的论文和专利，导出 CSV/JSON，并可下载知网论文 PDF。工具复用用户**已登录**的 VPN 会话，本身不输入账号密码。

## 关键约束（务必先读）

- **工具不代填账号密码、不绕过验证码**。VPN 登录、知网滑块验证必须由用户在浏览器里手动完成。
- **登录方式（直接用这个，别搞复杂）**：直接运行工具即可，它会**自动弹出一个 Chrome 窗口**；提示用户在该窗口里**登录一次校园网 VPN**（https://vpn.cumtb.edu.cn/portal/#!/service ），工具会等待登录完成后自动继续。**不需要事先手动启动带调试端口的浏览器，也不要依赖 profile 持久登录目录。**
- **⏳ 这是一个长耗时工具（long-running tool）**：启动浏览器、等待用户手动登录（最长约 3 分钟）、翻页检索、抓摘要、逐篇下载 PDF，整条命令可能耗时**几十秒到数分钟**。Agent 调用时请**把该命令的工具超时放宽（建议 ≥ 5 分钟）或放到后台运行**，**不要因为首屏暂时没有输出、或到达默认短超时就把命令判定为失败、更不要中途 kill**——等待用户登录和抓取过程静默是正常的。
- 检索结果来自真实网页，依赖网页结构；改版后需用 `-inspect` 诊断。

## 工具位置与获取

本仓库根目录即包含 **Windows 预编译** `cumtb-search.exe`，clone 后可直接运行，无需 Go 环境。
非 Windows 主机或需要更新时，自行编译（需 Go ≥ 1.25）：

```bash
cd cumtb-search            # 仓库目录
go build -o cumtb-search.exe .
```

依赖已在 `go.mod` / `go.sum` 中锁定，`go build` 会自动拉取（go-rod）。浏览器复用系统的 Chrome/Edge，无需联网下载。

> 作为 Agent 技能安装时，把本目录（至少 `SKILL.md` + `cumtb-search.exe`）复制到该 Agent 的技能目录，例如 Codex CLI 的 `~/.codex/skills/cumtb-search/`、Qoder 的 `~/.qoder-cn/skills/cumtb-search/`，然后重启该 Agent 让其扫描到技能。下文命令中的 `cumtb-search.exe` 均指该技能/仓库目录下的可执行文件（写绝对路径亦可）。

## 使用流程

### 第 1 步：直接运行，让用户在弹出的浏览器里登录 VPN

**不要**提前用命令行启动带调试端口的浏览器，也**不要**依赖 profile 持久登录目录。直接运行工具：它会启动并**弹出一个 Chrome 窗口**，若检测到未登录 VPN 就停下来，提示用户在窗口里**登录一次校园网 VPN**（https://vpn.cumtb.edu.cn/portal/#!/service ）。工具会**自动等待**（最长约 3 分钟），登录成功后继续检索。

> 知网若弹出"向右滑动"安全验证，同样由用户在该窗口里手动滑一次，工具不会自动绕过。
> 首次登录后，同一浏览器实例内后续检索可直接复用会话，无需重复登录。

### 第 2 步：运行检索

在仓库/技能目录下执行（或对 `cumtb-search.exe` 写绝对路径）。直接运行，工具会弹浏览器让你登录：

```bash
cd cumtb-search            # 仓库目录，或已安装的 ~/.codex/skills/cumtb-search 等技能目录
./cumtb-search.exe <其他参数>
```

> ⏳ 长耗时命令：agent 调用请给足工具超时（≥5 分钟）或后台运行，别中途打断用户登录。

常用示例（均**不带 `-cdp`**，首次会弹浏览器要求登录一次 VPN）：

```bash
# 万方论文 → CSV
cumtb-search.exe -site wanfang -type paper -kw "人工智能" -out wanfang_paper.csv

# 万方专利 → JSON
cumtb-search.exe -site wanfang -type patent -kw "人工智能" -out wanfang_patent.json

# 知网论文，抓 3 页
cumtb-search.exe -site cnki -type paper -kw "深度学习" -pages 3 -out cnki.csv

# 直接打印到终端（不写文件）
cumtb-search.exe -site wanfang -type paper -kw "碳中和"

# 知网论文 + 下载 PDF（前 5 篇，指定目录）
cumtb-search.exe -site cnki -type paper -kw "机器学习" \
  -download -downloadlimit 5 -downloaddir "D:\论文PDF" -out result.csv

# 知网按作者检索
cumtb-search.exe -site cnki -type paper -field 作者 -kw "邱志伟" -out by_author.csv

# 知网限定文献来源（某刊）
cumtb-search.exe -site cnki -type paper -field 文献来源 -kw "计算机学报" -out in_journal.csv

# 知网只看北大核心 + 下载前 5 篇
cumtb-search.exe -site cnki -type paper -kw "采矿" \
  -core "北大核心" -download -downloadlimit 5 -out core_only.csv

# 抓摘要（知网逐条开详情页；万方直接从结果页解析）
cumtb-search.exe -site cnki -type paper -kw "深度学习" -abstract -abstractlimit 10 -out with_abs.csv

# 万方论文抓摘要（不额外开页）
cumtb-search.exe -site wanfang -type paper -kw "碳中和" -abstract -out wf_abs.csv
```

### 第 3 步：确认结果

- 终端会打印抓取条数；有 `-out` 则写入文件（CSV 带 BOM，Excel 可直接打开）。
- 加了 `-download` 时，PDF 保存为 `序号_标题.pdf`，CSV/JSON 增加"PDF文件""下载状态"两列。
- **知网论文**额外导出"发表时间""被引""下载量"三列（"网络首发"条目可能无被引/下载数，留空属正常）。
- `-field` 字段切换与 `-core` 核心刊筛选**仅知网论文**生效；万方会自动忽略并提示。
- 知网字段/核心刊是通过**驱动真实页面 UI**（点字段下拉、点来源类别 facet）实现的，对知网改版较稳健；若选项定位失败会打印 ⚠ 告警并回退（字段→主题，核心→未筛选结果），不会静默出错。
- `-core` 的来源类别 facet 在勾选后为**单选语义**（选一项后该组会重渲染消失），因此建议**每次只指定一个**核心刊类别。
- **摘要（`-abstract`）**：导出新增"摘要"列。**知网论文/专利**逐条打开详情页提取（受 `-abstractlimit` 限制，`0`=全部）；**万方**从结果页文本直接解析，不额外开页。`-download` 与 `-abstract` 同用时，已下载的论文复用其详情页，不重复开页。
- **判断论文内容时优先看摘要，而非标题**：标题常宽泛或含误导词，摘要才反映真实研究对象、方法与结论。批量检索建议先 `-abstract` 拉摘要做初筛（人工或让 AI 依据摘要判断相关性），再对命中的条目 `-download` 取全文，省时省流量。

## 参数说明

| 参数 | 说明 | 默认值 |
| --- | --- | --- |
| `-site` | `wanfang`(万方) 或 `cnki`(知网) | `wanfang` |
| `-type` | `paper`(论文) 或 `patent`(专利) | `paper` |
| `-kw` | 检索关键词（必填） | - |
| `-pages` | 抓取页数 | `1` |
| `-out` | 输出文件路径；留空打印到终端 | - |
| `-format` | `csv`/`json`（`-out` 带扩展名时自动识别） | `csv` |
| `-cdp` | （可选·进阶）复用你已手动开好并登录的调试浏览器地址，如 `http://127.0.0.1:9222`。默认**不用**，直接运行让它弹窗登录即可 | - |
| `-profile` | （可选）自建浏览器的内部数据目录，仅用于改保存位置；**不作为登录方式**，正常无需设置 | `~/.cumtb-search-profile` |
| `-bin` | 浏览器可执行文件；留空自动探测系统 Chrome/Edge | - |
| `-headless` | 无头模式（首次登录时勿用） | `false` |
| `-download` | 下载结果 PDF 全文（仅知网论文支持） | `false` |
| `-downloaddir` | PDF 保存目录 | `./downloads` |
| `-downloadlimit` | 最多下载前 N 篇，`0`=全部 | `0` |
| `-field` | 知网检索字段：主题/篇名/关键词/摘要/作者/第一作者/通讯作者/作者单位/文献来源/DOI/分类号/基金（支持英文别名）。仅知网 | `主题` |
| `-core` | 知网论文核心刊类别筛选（建议单个）：北大核心/CSSCI/SCI/EI/CSCD/AMI；指定后自动走学术期刊库 | - |
| `-abstract` | 抓取每条结果摘要，导出新增"摘要"列。知网论文/专利逐条开详情页提取；万方从结果页文本解析（不额外开页） | `false` |
| `-abstractlimit` | 知网抓摘要时最多打开前 N 条详情页，`0`=全部；万方忽略 | `0` |
| `-dump` | 打印每条结果的调试信息 | `false` |
| `-inspect` | 诊断模式：打印页面标题/文本/输入框/链接 | `false` |

## PDF 下载能力（实测，校园 VPN 环境）

| 组合 | 能否下载 PDF | 原因 |
| --- | --- | --- |
| 知网论文 `-site cnki -type paper` | ✅ 可以 | 详情页有"PDF下载"按钮，学校已开通，实测下到真实 PDF |
| 知网专利 `-site cnki -type patent` | ❌ 不支持 | 详情页只有著录项目和摘要，无全文 PDF |
| 万方专利 `-site wanfang -type patent` | ❌ 不支持 | 下载走交易页，提示"机构账号未开通本资源" |
| 万方论文 `-site wanfang -type paper` | ❌ 暂未支持 | 需走交易/权限流程 |

> 对不支持的组合，工具会明确提示并正常导出检索结果（不含 PDF），不会静默失败。
> "软著"：万方和知网都不收录软件著作权，本工具不涉及。

## 排障

- **抓到 0 条**：多半是 VPN 登录态失效或触发了知网滑块验证。让用户重新登录或在浏览器里手动滑一次验证后重试。
- **知网"请完成安全验证"**：短时间连续检索会触发反爬，工具会暂停提示。人工滑动后继续，不要自动绕过。
- **万方"链接"列为空**：万方位结果由前端 JS 渲染，详情链接无法批量提取；标题/作者/来源等核心字段正常。
- **解析失效（网站改版）**：加 `-inspect` 打印页面结构，据此调整 `parse.go`（万方文本解析）或 `main.go` 里的 `extractJS`（知网 DOM 解析），然后 `go build -o cumtb-search.exe .` 重新编译并覆盖技能目录下的 exe。

## 重新编译（源码更新后）

```bash
cd cumtb-search                       # 仓库/源码目录
go build -o cumtb-search.exe .
# 若作为技能安装，覆盖到技能目录，例如：
cp cumtb-search.exe ~/.codex/skills/cumtb-search/cumtb-search.exe
```
