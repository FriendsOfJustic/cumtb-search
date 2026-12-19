package main

import (
	"regexp"
	"strconv"
	"strings"
)

// parseWanfangText 从万方结果页 body.innerText 解析结果条目。
// 万方新版结果列表用 JS 渲染，标题通常不是 <a>，因此直接按文本结构解析更稳。
// 单条文本形如：
//
//	"1.人工智能在空间天气建模中的应用综述 [期刊论文]张灵倩李晖魏新华等-《地球物理学报》...下载：631"
var (
	// 条目起始：序号 + 点。用较严格的边界避免误伤 "2026."、"1 / 70579" 等。
	wfStartRe = regexp.MustCompile(`(?:^|\s)(\d{1,3})\.\S`)
	wfMetaRe  = regexp.MustCompile(`\s*\[([^\]]{1,10})\]\s*(.*?)\s*-《([^》]+)》`)
	wfDlRe    = regexp.MustCompile(`下载：(\d+)`)
	// 摘要：万方结果列表文本里「摘要：」后的正文，直到操作链接/下一区块。
	wfAbsRe = regexp.MustCompile(`摘要[:：]\s*([\s\S]+?)(?:在线阅读|下载全文|全文下载|下载阅读|网络首发|快报|引用|收藏|评审材料|$)`)
)

// extractWanfangAbstract 从条目文本中提取「摘要：」后的正文（清洗空白）。
func extractWanfangAbstract(chunk string) string {
	m := wfAbsRe.FindStringSubmatch(chunk)
	if len(m) < 2 {
		return ""
	}
	s := strings.Join(strings.Fields(m[1]), " ")
	s = strings.TrimRight(s, " ，,。.、；;")
	return s
}

// parseWanfangPatentText 解析万方专利检索结果。
// 文本形如："1.标题 [专利]公开号申请人申请日：2023-03-30 公开日：...摘要：..."
var wfPatentStartRe = regexp.MustCompile(`(?:^|\s)(\d{1,3})\.\S`)

func parseWanfangPatentText(text string) []Result {
	text = strings.Join(strings.Fields(text), " ")
	locs := wfPatentStartRe.FindAllStringSubmatchIndex(text, -1)
	results := make([]Result, 0, len(locs))
	for i, loc := range locs {
		num, _ := strconv.Atoi(text[loc[2]:loc[3]])
		if num != i+1 {
			continue
		}
		start := loc[3] + 1
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		chunk := strings.TrimSpace(text[start:end])
		if len(chunk) < 8 {
			continue
		}
		// 标题到 [专利] 之前
		title := chunk
		source := ""
		if idx := strings.Index(chunk, "[专利]"); idx >= 0 {
			title = strings.TrimSpace(chunk[:idx])
			rest := strings.TrimSpace(chunk[idx+len("[专利]"):])
			// 来源=公开号：紧跟 [专利] 后的第一个 token（如 US12723079B2 / EP4673465A1 / CNxxxx）
			if sp := strings.IndexAny(rest, " 申请"); sp > 0 {
				source = rest[:sp]
			} else if len(rest) > 0 {
				source = strings.Fields(rest)[0]
			}
		}
		title = strings.ReplaceAll(title, " ", "")
		if len(title) < 4 || strings.Contains(title, "条文献") {
			continue
		}
		results = append(results, Result{
			Index:    i + 1,
			Title:    title,
			Source:   source,
			Abstract: extractWanfangAbstract(chunk),
		})
	}
	return results
}

func parseWanfangText(text string) []Result {
	text = strings.Join(strings.Fields(text), " ")

	// 用条目起始位置切分
	locs := wfStartRe.FindAllStringSubmatchIndex(text, -1)
	results := make([]Result, 0, len(locs))
	for i, loc := range locs {
		num, _ := strconv.Atoi(text[loc[2]:loc[3]])
		// 只接受从 1 开始递增的序号，过滤年份/页码等噪声
		if num != i+1 {
			continue
		}
		// 正则 (\d+)\.\S 的 loc[3] 是数字结束、loc[1] 是点后首字符之后。
		// 标题应从「点」之后开始：点位于 loc[3]，其后第一个字节即标题起点。
		start := loc[3] + 1 // 跳过 '.'（ASCII 单字节）
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0] // 下一条目起始（含前导空白）
		}
		chunk := strings.TrimSpace(text[start:end])

		// 元信息：[类型]作者-《来源》
		meta := wfMetaRe.FindStringSubmatchIndex(chunk)
		title, authors, source := chunk, "", ""
		if len(meta) >= 6 {
			title = strings.TrimSpace(chunk[:meta[0]])
			authors = strings.TrimSpace(chunk[meta[4]:meta[5]])
			source = strings.TrimSpace(chunk[meta[6]:meta[7]])
		}
		// 去掉标题里高亮拆分产生的空格
		title = strings.ReplaceAll(title, " ", "")
		if title == "" || len(title) < 4 || strings.Contains(title, "条文献") {
			continue
		}
		results = append(results, Result{
			Index:    i + 1,
			Title:    title,
			Authors:  authors,
			Source:   source,
			Abstract: extractWanfangAbstract(chunk),
		})
	}
	return results
}
