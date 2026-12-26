// 本文件属于 importer 包，负责解析 Confluence Space 导出的 ZIP（entities.xml 或 HTML 页面）与单页 HTML/XML 并转换为 Markdown。
package importer

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
)

// 预编译的 Confluence storage XHTML 宏匹配正则。
var (
	// reAcCodeMacro 匹配 Confluence 代码宏块（忽略大小写且点号匹配换行）。
	reAcCodeMacro = regexp.MustCompile(`(?is)<ac:structured-macro[^>]*ac:name=["']code["'][^>]*>(.*?)</ac:structured-macro>`)
	// reAcParamLang 匹配代码宏中的 language 参数并捕获语言名。
	reAcParamLang = regexp.MustCompile(`(?is)<ac:parameter[^>]*ac:name=["']language["'][^>]*>(.*?)</ac:parameter>`)
	// reAcPlainBody 匹配代码宏纯文本体中的 CDATA 代码内容。
	reAcPlainBody = regexp.MustCompile(`(?is)<ac:plain-text-body><!\[CDATA\[(.*?)\]\]></ac:plain-text-body>`)
	// reAcMacroAny 匹配其余任意 ac/ri 命名空间的 XML 起止标签。
	reAcMacroAny = regexp.MustCompile(`(?is)</?(?:ac|ri):[^>]+>`)
)

// ConfluenceStorageToMarkdown 将 Confluence storage XHTML 宏（含 code macro）转换为干净 Markdown。
func ConfluenceStorageToMarkdown(title, storageHTML string) (string, string) {
	// 先将 Confluence 代码宏替换为标准 <pre><code> 标签，以便后续 HTMLToMarkdown 保留代码块语言。
	cleaned := reAcCodeMacro.ReplaceAllStringFunc(storageHTML, func(raw string) string {
		// 默认不指定代码语言。
		lang := ""
		// 提取代码宏里的 language 参数值。
		if m := reAcParamLang.FindStringSubmatch(raw); len(m) == 2 {
			// 去除语言标识首尾空白。
			lang = strings.TrimSpace(m[1])
		}
		// 默认代码正文为空字符串。
		code := ""
		// 提取 CDATA 中的原始代码正文。
		if m := reAcPlainBody.FindStringSubmatch(raw); len(m) == 2 {
			// 去掉代码末尾多余换行，避免多余空行。
			code = strings.TrimRight(m[1], "\n")
		}
		// 转义代码正文中的 HTML 特殊字符并包成带语言 class 的 <pre><code> 块。
		return "\n\n<pre><code class=\"language-" + lang + "\">" + escapeSimpleHTML(code) + "</code></pre>\n\n"
	})
	// 移除剩余未处理的 Confluence ac/ri 宏标签。
	cleaned = reAcMacroAny.ReplaceAllString(cleaned, "")
	// 复用通用 HTML 转 Markdown 转换器并提取标题。
	return HTMLToMarkdown(cleaned, title)
}

// escapeSimpleHTML 转义字符串中的 &、<、> 字符，防止代码内容破坏 HTML 标签结构。
func escapeSimpleHTML(s string) string {
	// 按顺序替换 &、<、> 为对应 HTML 实体。
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// ParseConfluenceExport 解析 Confluence Space 导出的 ZIP（entities.xml）或单页 HTML/XML。
func ParseConfluenceExport(filename string, data []byte) ([]ParsedDoc, error) {
	// 文件名统一转小写以做扩展名判断。
	lower := strings.ToLower(filename)
	// ZIP 导出包走多文档解包解析流程。
	if strings.HasSuffix(lower, ".zip") {
		return parseConfluenceZIP(data)
	}
	// 单页文件去除 .html 后缀作为回退标题。
	base := strings.TrimSuffix(filename, ".html")
	// 若为 .xml 文件则继续去除 .xml 后缀。
	base = strings.TrimSuffix(base, ".xml")
	// 去除后缀后为空时使用默认中文标题。
	if strings.TrimSpace(base) == "" {
		base = "Confluence 导入文档"
	}
	// 将单页 Confluence storage HTML/XML 转换为 Markdown。
	title, md := ConfluenceStorageToMarkdown(base, string(data))
	// 转换结果为空白时返回解析错误。
	if strings.TrimSpace(md) == "" {
		return nil, fmt.Errorf("empty confluence export content")
	}
	// 以单元素切片返回解析出的文档。
	return []ParsedDoc{{Title: title, ContentMd: md}}, nil
}

// parseConfluenceZIP 解析 Confluence 导出的 ZIP 包，优先读取 entities.xml，其次回退到包内 HTML 页面。
func parseConfluenceZIP(data []byte) ([]ParsedDoc, error) {
	// 基于内存字节创建 ZIP 读取器。
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	// 压缩包格式非法时直接返回包装后的错误。
	if err != nil {
		return nil, fmt.Errorf("invalid confluence zip: %w", err)
	}
	// 暂存 Space 元数据与正文所在的 entities.xml 原始内容。
	var entitiesXML []byte
	// 收集包内的独立 HTML 页面作为回退解析结果。
	htmlDocs := []ParsedDoc{}
	// 遍历 ZIP 内的所有条目。
	for _, f := range zr.File {
		// 跳过目录条目。
		if f.FileInfo().IsDir() {
			continue
		}
		// 不区分大小写识别 entities.xml 文件。
		if strings.EqualFold(f.Name, "entities.xml") {
			// 打开 entities.xml 条目读取流。
			rc, err := f.Open()
			// 打开失败时跳过该条目继续扫描。
			if err != nil {
				continue
			}
			// 按 ZIP 总字节上限截断读取，防止解压炸弹耗尽内存（忽略读取错误）。
			entitiesXML, _ = io.ReadAll(io.LimitReader(rc, maxZipTotalBytes))
			// 关闭条目读取流。
			_ = rc.Close()
			continue
		}
		// 将条目名转小写以判断是否为 HTML 文件。
		ext := strings.ToLower(f.Name)
		// 在未达到单包文件数上限时收集 .html/.htm 页面。
		if (strings.HasSuffix(ext, ".html") || strings.HasSuffix(ext, ".htm")) && len(htmlDocs) < maxZipFiles {
			// 打开 HTML 条目读取流。
			rc, err := f.Open()
			// 打开失败时跳过该文件。
			if err != nil {
				continue
			}
			// 按单文件大小上限读取内容（忽略读取错误）。
			raw, _ := io.ReadAll(io.LimitReader(rc, maxSingleBytes))
			// 关闭条目读取流。
			_ = rc.Close()
			// 以文件名作为回退标题将 HTML 转换为 Markdown。
			t, md := ConfluenceStorageToMarkdown(f.Name, string(raw))
			// 仅保留转换后正文非空的文档。
			if strings.TrimSpace(md) != "" {
				htmlDocs = append(htmlDocs, ParsedDoc{Title: t, ContentMd: md})
			}
		}
	}
	// 存在 entities.xml 时优先解析结构化页面对象。
	if len(entitiesXML) > 0 {
		parsed := parseConfluenceEntities(entitiesXML)
		// 成功提取到文档时直接返回，不再使用 HTML 回退结果。
		if len(parsed) > 0 {
			return parsed, nil
		}
	}
	// 未提取到 entities.xml 文档时回退返回收集到的 HTML 页面。
	if len(htmlDocs) > 0 {
		return htmlDocs, nil
	}
	// 两者都为空时返回缺少有效内容的错误。
	return nil, fmt.Errorf("confluence zip missing entities.xml or html pages")
}

// parseConfluenceEntities 解析 Confluence entities.xml，关联 Page/BlogPost 与其引用的 BodyContent 正文。
func parseConfluenceEntities(xmlBytes []byte) []ParsedDoc {
	// prop 对应 XML 中 <property name="...">值</property> 属性节点。
	type prop struct {
		// Name 属性名称（如 title、body）。
		Name string `xml:"name,attr"`
		// Value 属性元素的文本内容。
		Value string `xml:",chardata"`
	}
	// obj 对应 XML 中 <object class="..." id="..."> 实体节点。
	type obj struct {
		// Class 实体类型名（如 BodyContent、Page、BlogPost）。
		Class string `xml:"class,attr"`
		// ID 实体唯一标识。
		ID string `xml:"id,attr"`
		// Props 实体包含的属性列表。
		Props []prop `xml:"property"`
		// Colls 实体包含的引用集合列表（如 bodyContents）。
		Colls []struct {
			// Name 集合名称。
			Name string `xml:"name,attr"`
			// Elements 集合中引用的子对象元素列表。
			Elements []struct {
				// Class 被引用对象的类名。
				Class string `xml:"class,attr"`
				// ID 被引用对象的标识。
				ID string `xml:"id"`
			} `xml:"element"`
		} `xml:"collection"`
	}
	// root 对应 entities.xml 根节点下的 object 列表。
	type root struct {
		// Objects 导出包中的所有对象记录。
		Objects []obj `xml:"object"`
	}
	// 声明 XML 反序列化目标结构体。
	var parsed root
	// 解析 entities.xml；格式错误时返回 nil 交由上层回退处理。
	if err := xml.Unmarshal(xmlBytes, &parsed); err != nil {
		return nil
	}
	// 建立 BodyContent ID 到正文 HTML 的索引表。
	bodies := map[string]string{}
	// 暂存解析出的页面与博客标题及其关联的 BodyContent ID 列表。
	pages := []struct {
		// title 页面或博客标题。
		title string
		// bodyIDs 关联的 BodyContent 对象 ID 列表。
		bodyIDs []string
	}{}
	// 第一遍遍历：分别收集 BodyContent 正文与 Page/BlogPost 元信息。
	for _, o := range parsed.Objects {
		// 处理正文内容对象。
		if o.Class == "BodyContent" {
			// 查找名为 body 的属性并按去除空白的 ID 写入映射表。
			for _, p := range o.Props {
				if p.Name == "body" {
					bodies[strings.TrimSpace(o.ID)] = p.Value
				}
			}
		}
		// 处理页面或博客文章对象。
		if o.Class == "Page" || o.Class == "BlogPost" {
			// 初始化当前页面标题。
			title := ""
			// 从属性列表中读取 title。
			for _, p := range o.Props {
				if p.Name == "title" {
					title = strings.TrimSpace(p.Value)
				}
			}
			// 收集该页面引用的所有 BodyContent ID。
			ids := []string{}
			// 从集合列表中定位 bodyContents 引用集合。
			for _, c := range o.Colls {
				if c.Name == "bodyContents" {
					// 逐个记录去空白后的正文对象 ID。
					for _, el := range c.Elements {
						ids = append(ids, strings.TrimSpace(el.ID))
					}
				}
			}
			// 仅收录标题非空的页面记录。
			if title != "" {
				pages = append(pages, struct {
					title   string
					bodyIDs []string
				}{title: title, bodyIDs: ids})
			}
		}
	}
	// 初始化输出的 Markdown 文档列表。
	out := []ParsedDoc{}
	// 第二遍遍历：为每个页面匹配正文并转换为 Markdown。
	for _, pg := range pages {
		// 达到单包最大文档数限制时停止处理。
		if len(out) >= maxZipFiles {
			break
		}
		// 存放匹配到的首个非空原始正文。
		var rawBody string
		// 按引用顺序查找第一个存在的非空 BodyContent。
		for _, id := range pg.bodyIDs {
			if b, ok := bodies[id]; ok && strings.TrimSpace(b) != "" {
				rawBody = b
				break
			}
		}
		// 没有可用正文的页面直接跳过。
		if strings.TrimSpace(rawBody) == "" {
			continue
		}
		// 将 storage HTML 转换为 Markdown 并确定最终标题。
		t, md := ConfluenceStorageToMarkdown(pg.title, rawBody)
		// 仅追加转换后正文非空的文档。
		if strings.TrimSpace(md) != "" {
			out = append(out, ParsedDoc{Title: t, ContentMd: md})
		}
	}
	// 返回解析完成的文档切片。
	return out
}

// ImportConfluence 处理 Confluence Space ZIP / HTML / XML 导入。
func (h *Handler) ImportConfluence(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的目标空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间标识格式非法时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 解析 multipart 上传表单，内存缓冲上限为 32 MiB。
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "无法解析上传文件")
		return
	}
	// 获取表单字段 file 对应的导出文件句柄与元信息。
	file, fh, err := r.FormFile("file")
	// 未上传文件或读取失败时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "请上传 Confluence 导出包 (.zip/.html/.xml)")
		return
	}
	// 确保请求结束时关闭上传文件流。
	defer file.Close()
	// 多读 1 字节用于检测是否超过 maxZipTotalBytes（32 MiB）上限。
	data, err := io.ReadAll(io.LimitReader(file, maxZipTotalBytes+1))
	// 读取失败或文件超过上限时返回 400。
	if err != nil || len(data) > maxZipTotalBytes {
		httpx.Error(w, r, http.StatusBadRequest, "FILE_TOO_LARGE", "导出文件超过 32 MiB 上限")
		return
	}
	// 根据文件名扩展名与内容解析出待导入文档列表。
	docs, err := ParseConfluenceExport(fh.Filename, data)
	// 解析失败时返回 400 并透传解析错误信息。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "PARSE_FAILED", err.Error())
		return
	}
	// 调用导入服务将解析结果写入目标空间，来源标记为 import。
	created, err := h.svc.ImportParsed(r.Context(), actorFrom(r), spaceID, docs, "import")
	// 服务层出错时映射为对应 HTTP 错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 记录 Confluence 导入成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "import.confluence",
		ResourceType: "space",
		ResourceID:   spaceID.String(),
		ResourceName: fh.Filename,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "从 Confluence 导入文档",
		Details:      map[string]any{"count": len(created)},
	})
	// 返回 201 状态码及导入文档数量与列表。
	httpx.Data(w, http.StatusCreated, map[string]any{"count": len(created), "documents": created})
}
