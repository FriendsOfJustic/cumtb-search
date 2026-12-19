# cumtb-search

中国矿业大学(北京)校园网 VPN 环境下的学术检索命令行工具。
用 Go 编写，基于 [go-rod](https://github.com/go-rod/rod) 驱动 Chrome，通过浏览器自动化完成检索，复用你已登录的 VPN 会话。

支持：

- 数据库：**万方**(`wanfang`) / **知网**(`cnki`)
- 类型：**论文**(`paper`) / **专利**(`patent`)
- 按关键词检索，导出 **CSV / JSON**（知网论文额外含 **发表时间 / 被引 / 下载量** 列）
- 知网支持多种检索字段（`-field`：主题/篇名/关键词/作者/文献来源/单位/DOI…）与核心刊类别筛选（`-core`：北大核心/CSSCI/SCI/EI/CSCD/AMI…）
- **抓取摘要**（`-abstract`）：知网论文/专利逐条打开详情页提取，万方直接从结果页文本解析；导出新增 **摘要** 列
- **下载 PDF 全文**（`-download`，目前仅知网论文可用，详见第五节）

## 零、快速开始（含 Agent 安装）

仓库已附带 **Windows 预编译** `cumtb-search.exe`，clone 即可直接运行；非 Windows 或需更新时用 Go 自行编译。

```bash
git clone https://github.com/FriendsOfJustic/cumtb-search.git
cd cumtb-search

# Windows：直接用预编译 exe
./cumtb-search.exe -h

# 其它平台 / 源码更新后（需 Go ≥ 1.25，依赖已锁定在 go.mod/go.sum）
go build -o cumtb-search.exe .
```

工具复用**已登录的校园网 VPN 浏览器会话**，本身不输入账号密码、不绕过验证码。最省事的用法：

```bash
# 1) 用调试端口启动 Chrome，并在弹出窗口里登录一次 VPN
"C:\Program Files\Google\Chrome\Application\chrome.exe" --remote-debugging-port=9222 --user-data-dir="%TEMP%\cumtb-cdp-profile"
# 2) 带 -cdp 复用该登录会话检索
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site cnki -type paper -kw "深度学习" -abstract -download -downloadlimit 3 -out result.csv
```

**注册为 Agent 技能（Codex / Qoder 等）**：把本目录的 `SKILL.md` 与 `cumtb-search.exe` 拷进该 Agent 的技能目录，重启 Agent 让它扫描到技能即可。例如：

```bash
mkdir -p ~/.codex/skills/cumtb-search
cp SKILL.md cumtb-search.exe ~/.codex/skills/cumtb-search/
```

> 之后 Agent 会在可用技能清单中看到 `cumtb-search`，用户说"知网检索/抓摘要/下载论文 PDF"等即可自动命中并按 `SKILL.md` 的流程执行。

## 一、准备

依赖：系统已安装 Chrome 或 Edge（工具会自动探测，无需联网下载浏览器）。
Go 依赖已在 `go.mod` 中，首次编译会自动拉取：

```bash
cd cumtb-search
go build -o cumtb-search.exe .
```

## 二、两种登录方式（二选一）

VPN 的登录态是会话级的，工具本身不输入账号密码。请选择一种方式让工具复用登录态：

### 方式 A：连接已登录的浏览器（推荐，可反复使用）

1. 用远程调试端口启动一个 Chrome，并在其中**登录一次 VPN**：

```bash
"C:\Program Files\Google\Chrome\Application\chrome.exe" --remote-debugging-port=9222 --user-data-dir="%TEMP%\cumtb-cdp-profile"
```

2. 在弹出的窗口登录 VPN 门户（https://vpn.cumtb.edu.cn/portal/#!/service）。
3. 之后所有检索都加 `-cdp http://127.0.0.1:9222` 参数，无需重复登录：

```bash
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site wanfang -type paper -kw "人工智能" -out result.csv
```

### 方式 B：工具自建浏览器（简单，但每次需登录一次）

不加 `-cdp` 直接运行，工具会弹出一个 Chrome 窗口。首次（及会话过期后）需在窗口里手动登录一次 VPN：

```bash
./cumtb-search.exe -site wanfang -type paper -kw "人工智能" -out result.csv
```

登录态保存在 `~/.cumtb-search-profile`。可用 `-profile` 指定其它目录。

## 三、检索命令示例

```bash
# 万方论文 → CSV
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site wanfang -type paper -kw "人工智能" -out wanfang_paper.csv

# 万方专利 → JSON
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site wanfang -type patent -kw "人工智能" -out wanfang_patent.json

# 知网论文，抓 3 页
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site cnki -type paper -kw "深度学习" -pages 3 -out cnki_paper.csv

# 直接打印到终端（不写文件）
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site wanfang -type paper -kw "碳中和"

# 知网论文 + 下载 PDF（保存到 ./downloads，全部下载）
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site cnki -type paper -kw "深度学习" -download -out result.csv

# 只下载前 5 篇，指定保存目录
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site cnki -type paper -kw "机器学习" \
  -download -downloadlimit 5 -downloaddir "D:\论文PDF" -out result.csv

# 知网按作者检索
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site cnki -type paper -field 作者 -kw "邱志伟" -out by_author.csv

# 知网按篇名检索
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site cnki -type paper -field 篇名 -kw "深度学习" -out by_title.csv

# 知网限定文献来源（某刊）
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site cnki -type paper -field 文献来源 -kw "计算机学报" -out in_journal.csv

# 知网只看北大核心 + 下载前 5 篇 PDF
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site cnki -type paper -kw "采矿" \
  -core "北大核心" -download -downloadlimit 5 -out core_only.csv

# 知网论文抓摘要（前 10 条详情页）
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site cnki -type paper -kw "深度学习" -abstract -abstractlimit 10 -out with_abs.csv

# 万方论文抓摘要（结果页文本直接解析，不额外开页）
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site wanfang -type paper -kw "碳中和" -abstract -out wf_abs.csv

# 知网专利也支持抓摘要
./cumtb-search.exe -cdp http://127.0.0.1:9222 -site cnki -type patent -kw "锂电池" -abstract -out patent_abs.csv
```

## 四、参数说明

| 参数 | 说明 | 默认值 |
| --- | --- | --- |
| `-site` | `wanfang`(万方) 或 `cnki`(知网) | `wanfang` |
| `-type` | `paper`(论文) 或 `patent`(专利) | `paper` |
| `-kw` | 检索关键词（必填） | - |
| `-pages` | 抓取页数 | `1` |
| `-out` | 输出文件路径；留空则打印到终端 | - |
| `-format` | 输出格式 `csv`/`json`（`-out` 带扩展名时自动识别） | `csv` |
| `-cdp` | 已登录浏览器的 CDP 地址，如 `http://127.0.0.1:9222` | - |
| `-profile` | 自建浏览器时的用户数据目录 | `~/.cumtb-search-profile` |
| `-bin` | 浏览器可执行文件；留空自动探测 | - |
| `-headless` | 无头模式（首次登录时不要用） | `false` |
| `-dump` | 打印每条结果的调试信息 | `false` |
| `-inspect` | 诊断模式：打印页面标题/文本/输入框/链接 | `false` |
| `-download` | 下载结果 PDF 全文（仅知网论文支持） | `false` |
| `-downloaddir` | PDF 保存目录 | `./downloads` |
| `-downloadlimit` | 最多下载前 N 篇，`0`=全部 | `0` |
| `-field` | 知网检索字段：`主题`/`篇名`/`关键词`/`摘要`/`作者`/`第一作者`/`通讯作者`/`作者单位`/`文献来源`/`DOI`/`分类号`/`基金`（支持英文别名 author/title/keyword 等）。仅知网生效 | `主题` |
| `-core` | 知网论文核心刊类别筛选（建议单个）：`北大核心`/`CSSCI`/`SCI`/`EI`/`CSCD`/`AMI`/`WJCI`。指定后自动改走「学术期刊」库以勾选来源类别 facet | - |
| `-abstract` | 抓取每条结果摘要，导出新增「摘要」列。知网论文/专利逐条打开详情页提取；万方从结果页文本解析（无额外开页） | `false` |
| `-abstractlimit` | 知网抓摘要时最多打开前 N 条详情页，`0`=全部；万方忽略此参数 | `0` |

## 五、PDF 下载功能说明

`-download` 会对每条结果进入详情页、点击"PDF下载"、保存为 `序号_标题.pdf`，并在导出的 CSV/JSON 里增加"PDF文件"和"下载状态"两列。

## 四·五、摘要抓取（`-abstract`）

加 `-abstract` 后，导出增加 **"摘要"** 列：

- **知网论文 / 专利**：逐条打开详情页提取（优先 `#ChDivSummary`，回退到"摘要"标签后的正文）。受 `-abstractlimit` 控制最多开几页（`0`=全部）。与 `-download` 同时使用时，已下载过的论文会复用已打开的详情页，不重复开页。
- **万方**：摘要本就在结果列表文本里，直接解析，不额外开页。

> 建议：**优先根据摘要判断论文/专利的实际内容，而不是只看标题**。标题常宽泛或含误导词，摘要才说明真实研究对象、方法与结论。批量检索时可先 `-abstract` 拉摘要做人工/AI 初筛，再对符合的条目 `-download` 取全文，省时省流量。

**实测支持情况（校园 VPN 环境）：**

| 组合 | 能否下载 PDF | 原因 |
| --- | --- | --- |
| **知网论文** (`-site cnki -type paper`) | ✅ 可以 | 详情页有"PDF下载"按钮，学校机构已开通，实测下到真实 PDF |
| 知网专利 (`-site cnki -type patent`) | ❌ 不支持 | 详情页只有著录项目和摘要，不提供全文 PDF 下载 |
| 万方专利 (`-site wanfang -type patent`) | ❌ 不支持 | 下载走交易页，实测提示"机构账号未开通本资源" |
| 万方论文 (`-site wanfang -type paper`) | ❌ 暂未支持 | 需走交易/权限流程 |

对不支持的组合，工具会给出明确提示并正常导出检索结果（只是不含 PDF），不会静默失败。

关于"软著"：万方和知网都不收录软件著作权。软著在中国版权保护中心登记，公开的是登记公告/证书，没有"论文式 PDF 全文"，故本工具不涉及。你说的"软著"若是"专利"的口误，则按上表专利的处理方式。

## 六、已知限制

- **知网滑块验证码**：知网对短时间内的连续检索会触发"向右滑动"安全验证。工具检测到后会暂停并提示你手动完成（不自动绕过反爬）。批量下载时若中途触发，需手动滑一次。
- **登录态时效**：VPN 会话由学校服务器控制，过期后需重新登录一次（方式 A 只需在那个持久窗口里登录，方式 B 会弹窗提示）。知网下载同样依赖该会话。
- **结果字段**：万方结果由前端 JS 渲染，详情链接需在页面内点击获取，因此导出中"链接"列可能为空；标题/作者/来源/公开号等核心字段正常。
- **下载速度**：逐篇打开详情页下载，20 篇约需十几秒到数十秒；建议先用 `-downloadlimit` 试几篇。
- 检索依赖网页结构，若万方/知网改版导致解析失效，可用 `-inspect` 查看页面结构后调整 `parse.go` 或 `extractJS`。
