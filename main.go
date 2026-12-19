// Command cumtb-search 在校园 VPN 环境下检索万方 / 知网的论文与专利。
//
// 设计要点：
//   - 使用 go-rod 通过 CDP 驱动一个带「持久化 user-data-dir」的 Chrome：
//     首次运行需要你在弹出的浏览器里手动登录一次 VPN（密码环节不自动化），
//     登录态会保存在 profile 中，后续运行直接复用。
//   - 也可以用 -cdp 参数连接到一个已经开启远程调试并且登录过 VPN 的浏览器。
//   - 检索 URL 来自实站点探索，抓取结果时用「链接.href 模式」识别条目，
//     对两站改版有更好的容错。
package main

import (
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/launcher"
)

// Result 一条检索结果。
type Result struct {
	Index          int    `json:"index" csv:"序号"`
	Title          string `json:"title" csv:"标题"`
	Authors        string `json:"authors" csv:"作者"`
	Source         string `json:"source" csv:"来源"`
	Date           string `json:"date,omitempty" csv:"发表时间"`
	Cite           string `json:"cite,omitempty" csv:"被引"`
	Download       string `json:"download,omitempty" csv:"下载量"`
	Abstract       string `json:"abstract,omitempty" csv:"摘要"`
	URL            string `json:"url" csv:"链接"`
	PDFFile        string `json:"pdf_file,omitempty" csv:"PDF文件"`
	DownloadStatus string `json:"download_status,omitempty" csv:"下载状态"`
	Raw            string `json:"raw,omitempty" csv:"-"`
}

const (
	vpnServiceURL = "https://vpn.cumtb.edu.cn/portal/#!/service"
	wanfangBase   = "https://s-wanfangdata-com-cn-s.vpn.cumtb.edu.cn:8118/"
	cnkiBase      = "https://kns-cnki-net-s.vpn.cumtb.edu.cn:8118/"

	// 知网跨库检索的 crossids 列表（从站点实际检索 URL 中提取）。
	cnkiCrossIDs = "YSTT4HG0%2CLSTPFY1C%2CEMRPGLPA%2CJUP3MUPD%2CMPMFIG1A%2CWQ0UVIAA%2CBLZOG7CK%2CPWFIRAGL%2CNLBO1Z6R%2CNN3FJMUV"
)

// 从页面用 JS 抽取结果。识别依据：标题链接指向文章/专利详情，
// 作者链接指向 author/detail，来源链接指向 knavi/magazine 等。
const extractJS = `() => {
  const out = [];
  const seen = new Set();
  // 标题链接：知网文章/专利详情页统一为 kcms2/article/abstract；万方为各类详情路径。
  // 排除 author/organ/keyword/knavi 等"非文献"详情链接。
  const titleRe = /kcms2\/article\/abstract|\/article\/abstract|article[-/]?detail|kcms2\/article\/detail|periodical\/detail|thesis\/detail|patent\/detail|\/paper\/detail/i;
  const badRe = /author\/detail|organ\/detail|keyword\/detail|fund\/detail|knavi\/detail|navi\/detail|magazine\//i;
  const authorRe = /author\/detail/i;
  const sourceRe = /knavi\/detail|magazine\/|navi\/detail/i;
  // 归一化：折叠空白，去掉结尾多余的分号/逗号（专利发明人锚文本自带 ';'）。
  const clean = s => (s || '').replace(/\\s+/g, ' ').replace(/[;；,，\\s]+$/, '').trim();

  document.querySelectorAll('a').forEach(a => {
    const href = a.href || '';
    if (badRe.test(href)) return;
    const title = (a.innerText || a.textContent || '').replace(/\\s+/g, ' ').trim();
    if (title.length < 2 || !titleRe.test(href)) return;
    if (seen.has(title)) return;
    seen.add(title);

    // 向上找最邻近的结果容器
    let box = a.closest('li, tr, [class*="result"], [class*="item"], [class*="list"]') || a.parentElement;
    let authors = '', source = '', date = '', cite = '', download = '';
    if (box) {
      // 知网论文/专利结果都是表格行，各有专用单元格 class，按单元格取文本最可靠。
      // 论文行：.author .source .date .quote(被引) .download(下载)
      // 专利行：.inventor(发明人) .applicant(申请人)
      const cell = sel => { const e = box.querySelector(sel); return e ? clean(e.innerText) : ''; };
      const isPatent = !!box.querySelector('.inventor');
      authors = isPatent ? cell('.inventor') : cell('.author');
      source  = isPatent ? cell('.applicant') : cell('.source');
      if (!isPatent) { date = cell('.date'); cite = cell('.quote'); download = cell('.download'); }
      // 单元格缺失时回退到链接匹配（万方/旧版结构）。
      if (!authors) {
        authors = Array.from(box.querySelectorAll('a'))
          .filter(x => authorRe.test(x.href || ''))
          .map(x => clean(x.innerText)).filter(Boolean).join('; ');
      }
      if (!source) {
        source = Array.from(box.querySelectorAll('a'))
          .filter(x => sourceRe.test(x.href || ''))
          .map(x => clean(x.innerText)).filter(Boolean).join('; ');
      }
    }
    out.push({title, url: href, authors, source, date, cite, download, raw: box ? (box.innerText || '').replace(/\\s+/g, ' ').slice(0, 500) : ''});
  });
  return JSON.stringify(out);
}`

type options struct {
	site          string
	kind          string
	keyword       string
	pages         int
	out           string
	format        string
	profile       string
	cdp           string
	bin           string
	headless      bool
	dump          bool
	inspect       bool
	timeout       int
	download      bool   // 是否下载 PDF 全文
	downloadDir   string // PDF 下载保存目录
	downloadLimit int    // 最多下载几篇（0=全部）
	field         string // 知网检索字段（主题/篇名/关键词/作者...）
	core          string // 知网核心刊类别筛选，逗号分隔（北大核心/CSSCI/SCI/EI/CSCD/AMI）
	abstract      bool   // 是否抓取摘要
	abstractLimit int    // 知网抓摘要时最多处理前 N 条（0=全部）
}

func main() {
	var o options
	flag.StringVar(&o.site, "site", "wanfang", "数据库：wanfang(万方) 或 cnki(知网)")
	flag.StringVar(&o.kind, "type", "paper", "类型：paper(论文) 或 patent(专利)")
	flag.StringVar(&o.keyword, "kw", "", "检索关键词（必填）")
	flag.IntVar(&o.pages, "pages", 1, "抓取页数（每页约 10-20 条）")
	flag.StringVar(&o.out, "out", "", "输出文件路径；为空则打印到终端")
	flag.StringVar(&o.format, "format", "csv", "输出格式：csv 或 json（当 -out 未指定扩展名时用）")
	flag.StringVar(&o.profile, "profile", "", "浏览器 profile 目录；默认 ~/.cumtb-search-profile")
	flag.StringVar(&o.cdp, "cdp", "", "连接到已开启远程调试的浏览器，如 http://127.0.0.1:9222")
	flag.StringVar(&o.bin, "bin", "", "浏览器可执行文件；为空则自动探测系统 Chrome/Edge")
	flag.BoolVar(&o.headless, "headless", false, "无头模式（首次登录 VPN 时请勿使用）")
	flag.BoolVar(&o.dump, "dump", false, "打印每条结果的原始文本，便于调试抓取")
	flag.BoolVar(&o.inspect, "inspect", false, "诊断模式：打印页面标题、URL 和前若干链接，便于校准选择器")
	flag.IntVar(&o.timeout, "timeout", 90, "单次页面等待超时（秒）")
	flag.BoolVar(&o.download, "download", false, "下载检索结果的 PDF 全文（目前仅知网论文可用，需机构已开通权限）")
	flag.StringVar(&o.downloadDir, "downloaddir", "", "PDF 下载保存目录；默认为 ./downloads")
	flag.IntVar(&o.downloadLimit, "downloadlimit", 0, "最多下载前 N 篇（0=全部）")
	flag.StringVar(&o.field, "field", "主题", "知网检索字段：主题/篇名/关键词/摘要/作者/第一作者/通讯作者/作者单位/文献来源/DOI/分类号/基金（仅知网；支持英文别名）")
	flag.StringVar(&o.core, "core", "", "知网论文核心刊类别筛选（建议单个）：北大核心/CSSCI/SCI/EI/CSCD/AMI/SCI 等；指定后自动走学术期刊库并勾选「来源类别」facet")
	flag.BoolVar(&o.abstract, "abstract", false, "抓取每条结果的摘要：知网逐条打开详情页提取，万方直接从结果页文本解析")
	flag.IntVar(&o.abstractLimit, "abstractlimit", 0, "知网抓摘要时最多打开前 N 条详情页（0=全部）；万方忽略此参数")
	flag.Parse()

	if o.keyword == "" {
		fmt.Fprintln(os.Stderr, "错误：请用 -kw 指定检索关键词")
		flag.Usage()
		os.Exit(2)
	}
	o.site = strings.ToLower(o.site)
	o.kind = strings.ToLower(o.kind)
	if o.site != "wanfang" && o.site != "cnki" {
		fmt.Fprintln(os.Stderr, "错误：-site 只能是 wanfang 或 cnki")
		os.Exit(2)
	}
	if o.kind != "paper" && o.kind != "patent" {
		fmt.Fprintln(os.Stderr, "错误：-type 只能是 paper 或 patent")
		os.Exit(2)
	}
	// -field / -core 仅知网生效。
	resolvedField, ok := normalizeCNKIField(o.field)
	if !ok {
		fmt.Fprintf(os.Stderr, "错误：未知 -field %q，可选：主题/篇名/关键词/摘要/作者/第一作者/通讯作者/作者单位/文献来源/DOI/分类号/基金\n", o.field)
		os.Exit(2)
	}
	o.field = resolvedField
	if o.site == "wanfang" && (o.field != "主题" || o.core != "") {
		fmt.Fprintln(os.Stderr, "提示：-field / -core 仅支持知网，万方检索将忽略这两个参数。")
	}
	if o.core != "" && o.kind == "patent" {
		fmt.Fprintln(os.Stderr, "提示：-core 核心刊筛选仅适用于知网论文，专利检索将忽略。")
		o.core = ""
	}
	if o.pages < 1 {
		o.pages = 1
	}
	if o.profile == "" {
		home := homeDir()
		o.profile = filepath.Join(home, ".cumtb-search-profile")
	}

	browser, closer, err := openBrowser(o)
	if err != nil {
		fmt.Fprintln(os.Stderr, "启动浏览器失败：", err)
		os.Exit(1)
	}
	defer closer()

	page := browser.MustPage()
	defer page.MustClose()
	page.MustSetViewport(1440, 900, 1, false)

	if err := ensureVPNLogin(page, o); err != nil {
		fmt.Fprintln(os.Stderr, "VPN 会话检查失败：", err)
		os.Exit(1)
	}

	var results []Result
	idx := 1
	for p := 1; p <= o.pages; p++ {
		entryURL := buildEntryURL(o, p)
		fmt.Fprintf(os.Stderr, "[%d/%d] 打开 %s\n", p, o.pages, entryURL)
		if err := search(page, entryURL, o, p); err != nil {
			fmt.Fprintf(os.Stderr, "  检索失败：%v\n", err)
			continue
		}
		if o.inspect {
			inspectPage(page)
		}
		items, err := extract(page, o)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  提取失败：%v\n", err)
			continue
		}
		for _, it := range items {
			it.Index = idx
			idx++
			results = append(results, it)
		}
		fmt.Fprintf(os.Stderr, "  获得 %d 条（累计 %d 条）\n", len(items), len(results))
		time.Sleep(800 * time.Millisecond)
	}

	if len(results) == 0 {
		fmt.Fprintln(os.Stderr, "未抓取到结果：可能是登录态失效、页面结构变化或无匹配结果。可加 -dump 调试。")
	}

	if o.download {
		downloadAll(browser, results, o)
	}
	if o.abstract {
		enrichAbstracts(browser, results, o)
	}

	if err := output(results, o); err != nil {
		fmt.Fprintln(os.Stderr, "输出失败：", err)
		os.Exit(1)
	}
}

func openBrowser(o options) (*rod.Browser, func(), error) {
	if o.cdp != "" {
		ctl := o.cdp
		// 允许传入 http://127.0.0.1:9222 这样的地址，自动解析出 ws endpoint。
		if strings.HasPrefix(ctl, "http://") || strings.HasPrefix(ctl, "https://") {
			resolved, err := resolveCDP(ctl)
			if err != nil {
				return nil, nil, fmt.Errorf("解析 CDP 地址失败: %w", err)
			}
			ctl = resolved
		}
		b := rod.New().ControlURL(ctl).MustConnect()
		return b, func() {}, nil
	}
	if err := os.MkdirAll(o.profile, 0755); err != nil {
		return nil, nil, err
	}
	// 使用持久化 profile：登录态可以跨运行复用。
	l := launcher.New().UserDataDir(o.profile).Headless(o.headless)
	if bin := o.bin; bin != "" {
		l = l.Bin(bin)
	} else if detected := detectBrowser(); detected != "" {
		l = l.Bin(detected)
	}
	ctl, err := l.Launch()
	if err != nil {
		return nil, nil, err
	}
	b := rod.New().ControlURL(ctl).MustConnect()
	return b, func() { _ = b.Close() }, nil
}

// ensureVPNLogin 访问服务门户；若被重定向到登录页，提示用户在浏览器中登录并等待。
func ensureVPNLogin(page *rod.Page, o options) error {
	page.MustNavigate(vpnServiceURL).MustWaitLoad()
	time.Sleep(1200 * time.Millisecond)
	cur := page.MustInfo().URL
	if !strings.Contains(cur, "/login") {
		return nil
	}
	if o.headless {
		return fmt.Errorf("检测到未登录 VPN；无头模式无法输入密码，请去掉 -headless 重新运行以完成一次登录")
	}
	fmt.Fprintln(os.Stderr, "==> 检测到未登录 VPN，请在弹出的浏览器窗口中手动登录（脚本会等待，最长 3 分钟）...")
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Second)
		cur = page.MustInfo().URL
		if !strings.Contains(cur, "/login") {
			fmt.Fprintln(os.Stderr, "==> 登录成功，登录态已保存到 profile。")
			time.Sleep(800 * time.Millisecond)
			return nil
		}
	}
	return fmt.Errorf("等待 VPN 登录超时")
}

// buildEntryURL 返回各数据库的入口页。检索采用「在搜索框输入并回车」的交互方式，
// 与真实用户操作一致（直接导航到带 q= 的结果页在万方会因缺失会话状态而返回 0 条）。
func buildEntryURL(o options, page int) string {
	kw := url.QueryEscape(o.keyword)
	if o.site == "wanfang" {
		// 万方：从结果页入口直接导航；首次由 search 负责输入关键词。
		path := "paper"
		if o.kind == "patent" {
			path = "patent"
		}
		if page == 1 {
			return wanfangBase + path
		}
		return fmt.Sprintf("%s%s?q=%s&p=%d", wanfangBase, path, kw, page)
	}
	if o.kind == "patent" {
		return cnkiBase + "res/category/patent"
	}
	// 指定核心刊类别时走「学术期刊」库（总库结果页无来源类别 facet）。
	if o.site == "cnki" && o.core != "" {
		return cnkiBase + "res/category/journal"
	}
	return cnkiBase + "kns8s/search"
}

func search(page *rod.Page, target string, o options, pageNum int) error {
	page.MustNavigate(target).MustWaitLoad()
	time.Sleep(1200 * time.Millisecond)

	typed := false
	if o.site == "wanfang" {
		// 万方首页/结果页的检索框
		boxes := page.MustElements("input[type='text'], input[placeholder*='海量资源'], input[placeholder*='检索'], input[placeholder*='专利中检索']")
		if len(boxes) > 0 {
			// 选第一个可见的文本输入框；专利页是"在...件专利中检索"
			setInput(boxes[0], o.keyword)
			typed = true
		}
	} else {
		// 知网：先按需切换检索字段（默认主题），再输入关键词回车。
		if o.field != "" && o.field != "主题" {
			selectCNKIField(page, o.field)
		}
		boxes := page.MustElements("textarea[name='txt_SearchText'], input[name='txt_SearchText'], input[placeholder*='文献'], input[placeholder*='检索']")
		if len(boxes) > 0 {
			setInput(boxes[0], o.keyword)
			typed = true
		}
	}
	if typed {
		page.MustWaitLoad()
	}

	// 检测知网滑块验证码：暂停等待用户手动完成（工具不自动绕过反爬）。
	if strings.Contains(page.MustInfo().URL, "/verify/") ||
		strings.Contains(page.MustEval(`() => document.body.innerText.slice(0,200)`).Str(), "安全验证") {
		fmt.Fprintln(os.Stderr, "  ⚠ 知网触发了滑块安全验证。请在浏览器窗口手动滑动完成验证（工具不会自动绕过）。")
		if !o.headless {
			for i := 0; i < 90; i++ { // 最多等 90 秒
				time.Sleep(1 * time.Second)
				u := page.MustInfo().URL
				if !strings.Contains(u, "/verify/") {
					fmt.Fprintln(os.Stderr, "  ✓ 验证已完成，继续检索。")
					page.MustWaitLoad()
					break
				}
			}
		}
	}

	// 等待异步检索结果填充：轮询直到出现结果条目或超时。
	waitForResults(page, o.site, 25*time.Second)

	// 知网论文 + 核心刊类别：勾选左侧「来源类别」facet 后重新等待结果渲染。
	if o.site == "cnki" && o.kind == "paper" && o.core != "" {
		if !applyCoreFilter(page, o.core) {
			fmt.Fprintf(os.Stderr, "  ⚠ 未能在页面上勾选核心刊类别 %v，返回未筛选结果。\n", o.core)
		}
		waitForResults(page, o.site, 25*time.Second)
	}

	// 触发懒加载
	page.MustEval(`() => window.scrollTo(0, document.body.scrollHeight)`)
	time.Sleep(600 * time.Millisecond)
	return nil
}

// waitForResults 轮询页面，直到出现检测结果条目（标题链接）或到超时。
// setInput 清空输入框并写入关键词后回车。
func setInput(el *rod.Element, text string) {
	el.MustClick()
	el.MustSelectAllText()
	el.MustInput(text)
	time.Sleep(300 * time.Millisecond)
	el.MustType(input.Enter)
}

// cnkiFieldAliases 把用户输入（中英文/简称）归一到知网检索框字段下拉的可见标签。
var cnkiFieldAliases = map[string]string{
	"subject": "主题", "theme": "主题", "su": "主题",
	"title": "篇名", "ti": "篇名", "tm": "篇名",
	"keyword": "关键词", "key": "关键词", "ky": "关键词",
	"abstract": "摘要", "ab": "摘要",
	"author": "作者", "au": "作者",
	"firstauthor": "第一作者", "first": "第一作者",
	"corresponding": "通讯作者", "correspond": "通讯作者", "cr": "通讯作者",
	"org": "作者单位", "institution": "作者单位", "affil": "作者单位",
	"journal": "文献来源", "source": "文献来源", "pub": "文献来源",
	"doi":  "DOI",
	"clc":  "分类号",
	"fund": "基金",
}

// normalizeCNKIField 解析字段名：空或别名命中则返回知网标签，未命中但已是合法标签则原样接受。
func normalizeCNKIField(in string) (string, bool) {
	s := strings.TrimSpace(in)
	if s == "" {
		return "主题", true
	}
	valid := map[string]bool{
		"主题": true, "篇名": true, "关键词": true, "摘要": true, "作者": true,
		"第一作者": true, "通讯作者": true, "作者单位": true, "文献来源": true,
		"DOI": true, "分类号": true, "基金": true, "全文": true, "篇关摘": true,
	}
	if valid[s] {
		return s, true
	}
	if mapped, ok := cnkiFieldAliases[strings.ToLower(s)]; ok {
		return mapped, true
	}
	return "", false
}

// coreLabelMap 把核心刊类别别名映射到知网「来源类别」facet 的可见选项标签。
var coreLabelMap = map[string]string{
	"北大核心": "北大核心", "pkuc": "北大核心", "pku": "北大核心", "核心": "北大核心",
	"cssci": "CSSCI", "南大核心": "CSSCI", "cscd": "CSCD",
	"sci": "SCI", "sci来源期刊": "SCI",
	"ei": "EI", "ei来源期刊": "EI",
	"ami": "AMI", "wjci": "WJCI",
}

// normalizeCore 解析 -core，返回去重后的知网 facet 标签列表。
func normalizeCore(in string) []string {
	if strings.TrimSpace(in) == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range strings.Split(in, ",") {
		key := strings.ToLower(strings.TrimSpace(p))
		if key == "" {
			continue
		}
		label, ok := coreLabelMap[key]
		if !ok {
			label = strings.TrimSpace(p)
		}
		if !seen[label] {
			seen[label] = true
			out = append(out, label)
		}
	}
	return out
}

// selectCNKIField 在知网检索框把字段下拉切换为 label。
// 先尝试点开字段下拉（若存在），再点选目标选项 <a>。选项即使处于未展开状态，
// 其节点通常已在 DOM 中，JS .click() 仍可触发知网的字段切换处理。
func selectCNKIField(page *rod.Page, label string) {
	// 打开下拉（best-effort，不同入口页控件类名不同，失败也无妨）。
	page.MustEval(`() => {
	  const el = Array.from(document.querySelectorAll('.sort-default *')).find(e => e.children.length === 0 && (e.innerText||'').trim().length > 0)
	    || Array.from(document.querySelectorAll('*')).find(e => e.children.length === 0 && (e.innerText||'').trim() === '主题');
	  if (el) el.click();
	}`)
	time.Sleep(400 * time.Millisecond)
	js := fmt.Sprintf(`() => {
	  const want = %q;
	  // 仅取「字段选项」的 <a>/<li>，排除详情链接等；精确匹配可见文本。
	  const items = Array.from(document.querySelectorAll('a, li, span, div')).filter(e =>
	    e.children.length === 0 && (e.innerText||'').trim() === want);
	  if (!items.length) return 'notfound';
	  const hit = items.find(e => e.closest('.sort-default, [class*=type], [class*=search], [class*=select], ul, dl')) || items[0];
	  hit.click();
	  return 'ok';
	}`, label)
	res := page.MustEval(js).Str()
	if res != "ok" {
		fmt.Fprintf(os.Stderr, "  ⚠ 知网字段下拉未找到选项「%s」，使用默认「主题」检索。\n", label)
	} else {
		fmt.Fprintf(os.Stderr, "  ✓ 检索字段切换为：%s\n", label)
		time.Sleep(300 * time.Millisecond)
	}
}

// applyCoreFilter 勾选知网学术期刊结果页左侧「来源类别」facet 中的核心刊选项。
// facet 组可能折叠，且勾选某项会触发结果区异步重渲染并重建 facet DOM；
// 因此每项前若选项不可见才展开（避免反复点击导致展开/收起来回翻转），并轮询等待目标出现。
func applyCoreFilter(page *rod.Page, coreCSV string) bool {
	labels := normalizeCore(coreCSV)
	if len(labels) == 0 {
		return false
	}
	// stepJS：定位「来源类别」组；选项不可见则展开，可见则尝试点击 label。
	stepJS := func(label string) string {
		return fmt.Sprintf(`() => {
		  const norm = s => (s||'').replace(/\\s+/g,'').replace(/[（(].*$/,'').trim();
		  const want = norm(%q);
		  const dt = Array.from(document.querySelectorAll('dt, .tit, [class*=tit]')).find(e => norm(e.innerText) === '来源类别');
		  if (!dt) return 'nodt';
		  const group = dt.closest('dl') || dt.parentElement;
		  const opts = Array.from(group.querySelectorAll('a, label, li, span')).filter(e =>
		    e.children.length === 0 && norm(e.innerText).length > 0 && norm(e.innerText) !== '来源类别');
		  if (opts.length === 0) { dt.click(); return 'expanded'; }
		  const hit = opts.find(e => norm(e.innerText) === want);
		  if (!hit) return 'notfound';
		  (hit.closest('a, label, li') || hit).click();
		  return 'ok';
		}`, label)
	}
	any := false
	for _, label := range labels {
		res := "nodt"
		for attempt := 0; attempt < 14; attempt++ {
			res = page.MustEval(stepJS(label)).Str()
			if res == "ok" {
				break // 仅在成功勾选时停止；notfound/expanded 继续轮询跨过重渲染中间态
			}
			time.Sleep(500 * time.Millisecond)
		}
		if res == "ok" {
			any = true
			fmt.Fprintf(os.Stderr, "  ✓ 已勾选来源类别：%s\n", label)
			time.Sleep(1500 * time.Millisecond) // 等结果区按新筛选完整重渲染
		} else {
			fmt.Fprintf(os.Stderr, "  ⚠ 未找到来源类别选项：%s\n", label)
		}
	}
	return any
}

func waitForResults(page *rod.Page, site string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	lastCount := -1
	stable := 0
	for time.Now().Before(deadline) {
		if site == "cnki" {
			// 知网结果标题是 <a> 链接；列表比"找到 N 条"统计文字更晚渲染，
			// 故以"标题链接数非零且连续两次不变"作为就绪信号，避免提取早于渲染抓到 0 条。
			cnt := page.MustEval(`() => {
			  let n = 0;
			  document.querySelectorAll('a').forEach(a => {
			    const h = a.href || '';
			    if (/kcms2\/article\/abstract|\/article\/abstract|periodical\/detail|thesis\/detail|patent\/detail|\/paper\/detail/i.test(h)) n++;
			  });
			  return n;
			}`).Int()
			if cnt > 0 && cnt == lastCount {
				stable++
				if stable >= 2 {
					return
				}
			} else {
				stable = 0
			}
			lastCount = cnt
		} else {
			// 万方结果为 JS 渲染文本，标题非 <a>，以"找到 N 条"统计文字判定加载完成。
			txt := page.MustEval(`() => document.body.innerText.slice(0,3000)`).Str()
			if strings.Contains(txt, "找到") && strings.Contains(txt, "条") {
				return
			}
		}
		time.Sleep(700 * time.Millisecond)
	}
}

// inspectPage 打印页面基础信息与链接样本，帮助校准抓取选择器。
func inspectPage(page *rod.Page) {
	title := page.MustEval(`() => document.title`).Str()
	href := page.MustInfo().URL
	fmt.Fprintf(os.Stderr, "  === INSPECT ===\n  title: %s\n  url: %s\n", title, href)
	bodyLen := page.MustEval(`() => document.body.innerText.length`).Int()
	fmt.Fprintf(os.Stderr, "  body 文本长度: %d\n", bodyLen)

	bodyText := page.MustEval(`() => document.body.innerText.replace(/\s+/g,' ').slice(0, 1500)`).Str()
	fmt.Fprintf(os.Stderr, "  body 文本: %s\n", bodyText)

	const inputJS = `() => Array.from(document.querySelectorAll('input,textarea')).map(e =>
	  (e.tagName + ' type=' + (e.getAttribute('type')||'') + ' ph=' + (e.getAttribute('placeholder')||'') +
	   ' name=' + (e.getAttribute('name')||'') + ' val=' + (e.value||'').slice(0,30))).join('\n')`
	fmt.Fprintln(os.Stderr, "  --- inputs ---")
	fmt.Fprintln(os.Stderr, page.MustEval(inputJS).Str())
	fmt.Fprintln(os.Stderr, "  --- end inputs ---")

	const dumpJS = `() => {
	  const all = document.querySelectorAll('a');
	  let s = 'a标签总数=' + all.length + '\n';
	  Array.from(all).slice(0, 60).forEach((a, i) => {
	    const t = (a.innerText||'').replace(/\s+/g,' ').trim().slice(0,50);
	    const h = (a.getAttribute('href')||'').slice(0,130);
	    s += '  a[' + i + '] text=' + t + ' :: href=' + h + '\n';
	  });
	  return s;
	}`
	fmt.Fprint(os.Stderr, page.MustEval(dumpJS).Str())
	fmt.Fprintf(os.Stderr, "  === END INSPECT ===\n")
}

func extract(page *rod.Page, o options) ([]Result, error) {
	var items []Result

	if o.site == "wanfang" {
		// 万方：结果用 JS 渲染、标题非 <a>，按 body.innerText 结构化解析。
		text := page.MustEval(`() => document.body.innerText`).Str()
		if o.kind == "patent" {
			items = parseWanfangPatentText(text)
		} else {
			items = parseWanfangText(text)
		}
		if !o.abstract {
			for i := range items {
				items[i].Abstract = ""
			}
		}
	} else {
		// 知网：结果标题是 <a href=.../kcms2/article/abstract>，用 DOM 解析。
		// extractJS 内部已 JSON.stringify，这里用 Str() 取字符串再反序列化。
		raw := page.MustEval(extractJS).Str()
		if o.dump {
			fmt.Fprintf(os.Stderr, "    [extract raw] %s\n", truncate(raw, 300))
		}
		if raw != "" && raw != "null" && raw != "[]" {
			if err := json.Unmarshal([]byte(raw), &items); err != nil {
				return nil, err
			}
		}
		// 知网返回的 a.href 是原始域名（kns.cnki.net），需改写为校园 VPN 代理域名，
		// 否则下载阶段在新标签打开时没有 VPN 会话。
		for i := range items {
			items[i].URL = proxyCNKIURL(items[i].URL)
		}
	}
	if o.dump {
		for _, it := range items {
			fmt.Fprintf(os.Stderr, "    [dump] %s | 作者:%s | 来源:%s | %s\n", it.Title, it.Authors, it.Source, it.URL)
			if it.Raw != "" {
				fmt.Fprintf(os.Stderr, "           raw: %s\n", it.Raw)
			}
		}
	}
	return items, nil
}

func output(results []Result, o options) error {
	if o.out == "" {
		for _, r := range results {
			extra := ""
			if r.Date != "" || r.Cite != "" || r.Download != "" {
				extra = fmt.Sprintf(" | %s 被引%s 下载%s", r.Date, r.Cite, r.Download)
			}
			fmt.Printf("%d. %s\n   作者: %s | 来源: %s%s\n", r.Index, r.Title, r.Authors, r.Source, extra)
			if r.Abstract != "" {
				ab := r.Abstract
				if len([]rune(ab)) > 160 {
					ab = string([]rune(ab)[:160]) + "…"
				}
				fmt.Printf("   摘要: %s\n", ab)
			}
			fmt.Printf("   %s\n", r.URL)
		}
		fmt.Fprintf(os.Stderr, "\n共 %d 条。\n", len(results))
		return nil
	}

	ext := strings.ToLower(filepath.Ext(o.out))
	format := o.format
	if ext == ".json" {
		format = "json"
	} else if ext == ".csv" {
		format = "csv"
	}
	if err := os.MkdirAll(filepath.Dir(o.out), 0755); err != nil {
		return err
	}
	f, err := os.Create(o.out)
	if err != nil {
		return err
	}
	defer f.Close()

	if format == "json" {
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		return enc.Encode(results)
	}

	// CSV 带 UTF-8 BOM，Excel 打开中文不乱码
	if _, err := f.WriteString("\xEF\xBB\xBF"); err != nil {
		return err
	}
	w := csv.NewWriter(f)
	defer w.Flush()
	if err := w.Write([]string{"序号", "标题", "作者", "来源", "发表时间", "被引", "下载量", "摘要", "链接", "PDF文件", "下载状态"}); err != nil {
		return err
	}
	for _, r := range results {
		if err := w.Write([]string{
			strconv.Itoa(r.Index), r.Title, r.Authors, r.Source, r.Date, r.Cite, r.Download, r.Abstract, r.URL, r.PDFFile, r.DownloadStatus,
		}); err != nil {
			return err
		}
	}
	fmt.Fprintf(os.Stderr, "已写出 %d 条到 %s\n", len(results), o.out)
	return nil
}

// truncate 截断字符串用于日志输出。
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return "."
}

// resolveCDP 把 http://host:port 转换为 /json/version 返回的 webSocketDebuggerUrl。
func resolveCDP(base string) (string, error) {
	base = strings.TrimRight(base, "/")
	resp, err := http.Get(base + "/json/version")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var info struct {
		WS string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return "", err
	}
	if info.WS == "" {
		return "", fmt.Errorf("未返回 webSocketDebuggerUrl")
	}
	return info.WS, nil
}

// detectBrowser 优先探测系统已安装的 Chrome / Edge，避免 rod 联网下载浏览器。
func detectBrowser() string {
	candidates := []string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}
