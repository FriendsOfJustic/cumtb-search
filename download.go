package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// abstractJS 在知网详情页（论文 kcms2/article/abstract、专利著录页）提取摘要文本。
// 优先取已知容器 #ChDivSummary；回退到「摘要」标签后的正文，覆盖专利著录项表格结构。
const abstractJS = `() => {
  const strip = s => (s||'').replace(/\s+/g,' ').trim().replace(/^(中文摘要|英文摘要|摘要|ABSTRACT|Abstract)\s*[:：]?\s*/,'');
  const known = ['#ChDivSummary','#EN_ChDivSummary','#EnDivSummary','.abstract-text','.absolute-text'];
  for (const sel of known) {
    const e = document.querySelector(sel);
    if (e) { const t = strip(e.innerText); if (t.length > 10) return t.slice(0,3000); }
  }
  const labels = Array.from(document.querySelectorAll('h1,h2,h3,h4,span,div,td,b,strong,label'));
  for (const n of labels) {
    const own = Array.from(n.childNodes).filter(x=>x.nodeType===3).map(x=>x.textContent).join('').replace(/\s+/g,'').trim();
    const t = (n.innerText||'').replace(/\s+/g,'').trim();
    if (own==='摘要' || own==='中文摘要' || t==='摘要' || t==='中文摘要') {
      let sib = n.nextElementSibling || (n.parentElement && n.parentElement.nextElementSibling);
      if (sib) { const s = strip(sib.innerText); if (s.length>10) return s.slice(0,3000); }
      const inline = strip((n.innerText||''));
      if (inline.length>10) return inline.slice(0,3000);
    }
  }
  return '';
}`

// cnkiAbstract 打开知网详情页并抓取摘要。遇到安全验证返回错误（不自动绕过）。
func cnkiAbstract(browser *rod.Browser, u string) (string, error) {
	page := browser.MustPage()
	defer page.MustClose()
	var abs string
	var caught error
	func() {
		defer func() {
			if v := recover(); v != nil {
				caught = fmt.Errorf("%v", v)
			}
		}()
		page.MustNavigate(u)
		time.Sleep(1400 * time.Millisecond)
		body := page.MustEval(`() => document.body.innerText.slice(0,200)`).Str()
		if strings.Contains(body, "安全验证") || strings.Contains(page.MustInfo().URL, "/verify/") {
			panic("知网安全验证，请手动完成后重试")
		}
		abs = page.MustEval(abstractJS).Str()
	}()
	if caught != nil {
		return "", fmt.Errorf("%v", cleanErr(caught))
	}
	return abs, nil
}

// enrichAbstracts 为设置了 -abstract 的结果补全摘要。
//   - 万方：摘要已在结果页文本中，extract 阶段解析，无需打开详情页。
//   - 知网：逐条打开详情页提取（-download 已下过的条目会复用，避免重复开页）。
func enrichAbstracts(browser *rod.Browser, results []Result, o options) {
	if o.site != "cnki" {
		return
	}
	limit := len(results)
	if o.abstractLimit > 0 && o.abstractLimit < limit {
		limit = o.abstractLimit
	}
	fmt.Fprintf(os.Stderr, "\n==> 抓取摘要（知网详情页，最多 %d 条）\n", limit)
	ok := 0
	for i := 0; i < limit; i++ {
		r := &results[i]
		if r.Abstract != "" {
			ok++ // download 阶段已填充
			continue
		}
		if r.URL == "" {
			continue
		}
		abs, err := cnkiAbstract(browser, r.URL)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  [%d] %s -> ⚠ 摘要抓取失败：%v\n", r.Index, shortTitle(r.Title), err)
			continue
		}
		r.Abstract = abs
		if abs != "" {
			ok++
		}
		fmt.Fprintf(os.Stderr, "  [%d] %s -> %s\n", r.Index, shortTitle(r.Title),
			map[bool]string{true: "已取摘要", false: "无摘要"}[abs != ""])
		time.Sleep(500 * time.Millisecond)
	}
	fmt.Fprintf(os.Stderr, "  摘要完成：%d/%d 条有摘要\n", ok, limit)
}

// proxyCNKIURL 把知网页面里 a.href 的原始域名（如 kns.cnki.net）改写为
// 校园 VPN 的重写域名（kns-cnki-net-s.vpn.cumtb.edu.cn:8118）。
// 已经在 vpn 域名的 URL 原样返回；非知网域名也原样返回。
func proxyCNKIURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	if !strings.HasSuffix(host, ".cnki.net") && host != "cnki.net" {
		return raw
	}
	if strings.Contains(host, ".vpn.") {
		return raw // 已是代理域名
	}
	// kns.cnki.net -> kns-cnki-net-s.vpn.cumtb.edu.cn:8118
	rewritten := strings.ReplaceAll(host, ".", "-") + "-s.vpn.cumtb.edu.cn:8118"
	u.Host = rewritten
	return u.String()
}

// downloadAll 批量下载检索结果的 PDF 全文。
//
// 实测结论（2026-12，校园 VPN 环境）：
//   - 知网论文：详情页有「PDF下载」按钮，机构已开通，可下载真实 PDF。支持。
//   - 知网专利：详情页是著录项目页，不提供全文 PDF 下载。不支持。
//   - 万方专利：下载走交易页，提示"机构账号未开通本资源"。不支持。
//   - 万方论文：走类似的交易/权限流程，本工具未做支持。
//
// 因此对不支持的组合给出明确提示，不静默失败。
func downloadAll(browser *rod.Browser, results []Result, o options) {
	if !(o.site == "cnki" && o.kind == "paper") {
		fmt.Fprintf(os.Stderr, "\n==> -download 目前仅支持「知网 -type paper（论文）」：\n")
		if o.site == "wanfang" && o.kind == "patent" {
			fmt.Fprintf(os.Stderr, "    万方专利 PDF 下载被机构权限拦截（实测提示\"机构账号未开通本资源\"），无法自动下载。\n")
		} else if o.site == "cnki" && o.kind == "patent" {
			fmt.Fprintf(os.Stderr, "    知网专利详情页不提供全文 PDF 下载，仅有著录项目与摘要。\n")
		} else {
			fmt.Fprintf(os.Stderr, "    该组合的全文下载需额外机构权限或走交易流程，暂未支持。\n")
		}
		fmt.Fprintf(os.Stderr, "    检索结果仍会正常导出，只是不含 PDF。\n\n")
		for i := range results {
			results[i].DownloadStatus = "不支持自动下载"
		}
		return
	}

	dir := o.downloadDir
	if dir == "" {
		dir = filepath.Join(".", "downloads")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "创建下载目录失败：%v\n", err)
		return
	}
	absDir, _ := filepath.Abs(dir)
	// 全局设置一次下载行为：文件以 GUID 命名落到 absDir。
	// 不用 rod 的 WaitDownload（其事件监听存在"下载先于监听完成"的竞态，会永久阻塞）。
	_ = proto.BrowserSetDownloadBehavior{
		Behavior:     proto.BrowserSetDownloadBehaviorBehaviorAllowAndName,
		DownloadPath: absDir,
	}.Call(browser)

	limit := len(results)
	if o.downloadLimit > 0 && o.downloadLimit < limit {
		limit = o.downloadLimit
	}
	fmt.Fprintf(os.Stderr, "\n==> 开始下载 %d 篇论文的 PDF，保存到 %s\n", limit, absDir)

	for i := 0; i < limit; i++ {
		r := &results[i]
		if r.URL == "" {
			r.DownloadStatus = "无详情页链接"
			fmt.Fprintf(os.Stderr, "  [%d] %s -> 无链接，跳过\n", r.Index, shortTitle(r.Title))
			continue
		}
		path, status := downloadOne(browser, r, absDir)
		r.PDFFile = path
		r.DownloadStatus = status
		fmt.Fprintf(os.Stderr, "  [%d] %s -> %s\n", r.Index, shortTitle(r.Title), status)
		time.Sleep(400 * time.Millisecond)
	}
}

// downloadOne 打开论文详情页，点击「PDF下载」按钮，等待下载完成并重命名。
func downloadOne(browser *rod.Browser, r *Result, dir string) (path string, status string) {
	page := browser.MustPage()
	defer page.MustClose()

	var caught error
	func() {
		defer func() {
			if v := recover(); v != nil {
				caught = fmt.Errorf("%v", v)
			}
		}()

		page.MustNavigate(r.URL)
		time.Sleep(1500 * time.Millisecond)

		// 触发滑块验证时提示用户（不自动绕过）
		body := page.MustEval(`() => document.body.innerText.slice(0,200)`).Str()
		if strings.Contains(body, "安全验证") || strings.Contains(page.MustInfo().URL, "/verify/") {
			panic("知网安全验证，请手动完成后重试")
		}

		// 顺带抓摘要（下载本就要开详情页，避免重复开页）
		if r.Abstract == "" {
			r.Abstract = page.MustEval(abstractJS).Str()
		}

		// 定位「PDF下载」按钮：按可见文本匹配。
		btn := findPDFButton(page)
		if btn == nil {
			panic("详情页未找到 PDF下载 按钮")
		}

		// 记录点击前已有的文件，点击后用轮询目录的方式等待新文件落盘且大小稳定。
		before := listFiles(dir)
		btn.MustClick()

		src := waitNewFile(dir, before, 30*time.Second)
		if src == "" {
			panic("未检测到下载文件（可能权限不足、需登录或触发了验证）")
		}

		// 校验是 PDF
		if !isPDF(src) {
			os.Remove(src)
			panic("下载的文件不是 PDF（可能被站点拦截为提示页）")
		}

		dst := filepath.Join(dir, safeFileName(r.Index, r.Title)+".pdf")
		if _, err := os.Stat(dst); err == nil {
			dst = filepath.Join(dir, fmt.Sprintf("%03d_%s_%d.pdf", r.Index, safeFileName(0, r.Title), r.Index))
		}
		if err := os.Rename(src, dst); err != nil {
			path = src
			status = fmt.Sprintf("已下载（重命名失败：%v）", err)
			return
		}
		path = dst
		status = "已下载"
	}()

	if caught != nil {
		return "", fmt.Sprintf("下载失败：%v", cleanErr(caught))
	}
	return path, status
}

// findPDFButton 在详情页查找「PDF下载」按钮。
// 用 JS 按可见文本定位并打标记，再用 rod 点击标记元素，避免遍历大量节点。
func findPDFButton(page *rod.Page) *rod.Element {
	const markJS = `() => {
	  const cands = Array.from(document.querySelectorAll('a, button, span, div'));
	  const el = cands.find(e => {
	    const t = (e.innerText || e.textContent || '').replace(/\s+/g,'').trim();
	    return t === 'PDF下载' || t === 'PDF全文下载';
	  });
	  if (!el) return false;
	  el.id = '__pdf_download_btn__';
	  return true;
	}`
	found := page.MustEval(markJS).Bool()
	if !found {
		return nil
	}
	return page.MustElement("#__pdf_download_btn__")
}

// safeFileName 把标题清洗成合法文件名。
func safeFileName(index int, title string) string {
	t := strings.TrimSpace(title)
	// 去掉 Windows 非法字符
	illegal := regexp.MustCompile(`[\\/:*?"<>|\r\n\t]`)
	t = illegal.ReplaceAllString(t, "")
	// 折叠空白
	t = regexp.MustCompile(`\s+`).ReplaceAllString(t, " ")
	if len(t) > 60 {
		t = t[:60]
	}
	if t == "" {
		t = "untitled"
	}
	if index > 0 {
		return fmt.Sprintf("%03d_%s", index, t)
	}
	return t
}

func shortTitle(t string) string {
	r := []rune(t)
	if len(r) > 24 {
		return string(r[:24]) + "…"
	}
	return t
}

// listFiles 返回目录下所有文件名集合。
func listFiles(dir string) map[string]bool {
	m := map[string]bool{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() {
			m[e.Name()] = true
		}
	}
	return m
}

// waitNewFile 轮询目录，等待出现一个"之前没有、且大小连续两次不变"的新文件。
func waitNewFile(dir string, before map[string]bool, timeout time.Duration) string {
	deadline := time.Now().Add(timeout)
	var lastSize int64 = -1
	lastPath := ""
	stable := 0
	for time.Now().Before(deadline) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() || before[e.Name()] {
				continue
			}
			full := filepath.Join(dir, e.Name())
			// 忽略正在写的 .crdownload 临时文件
			if strings.HasSuffix(strings.ToLower(e.Name()), ".crdownload") {
				continue
			}
			st, err := e.Info()
			if err != nil || st.Size() == 0 {
				continue
			}
			if e.Name() == lastPath && st.Size() == lastSize {
				stable++
				if stable >= 2 {
					return full
				}
			} else {
				lastPath = e.Name()
				lastSize = st.Size()
				stable = 0
			}
		}
		time.Sleep(400 * time.Millisecond)
	}
	return ""
}

// isPDF 检查文件头是否为 %PDF。
func isPDF(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 5)
	n, _ := f.Read(buf)
	return n == 5 && string(buf) == "%PDF-"
}

// cleanErr 简化 rod 的 panic 错误信息。
func cleanErr(err error) string {
	s := err.Error()
	if i := strings.Index(s, ":"); i >= 0 && strings.Contains(s, "error") {
		s = strings.TrimSpace(s[i+1:])
	}
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}
