// 本文件属于 importer 包，负责 Obsidian Vault ZIP 压缩包导入，包括目录层级重建、附件图片转存与双链同步。
package importer

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/rag/chunker"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// Obsidian Vault ZIP 解包安全限制常量。
const (
	// maxVaultEntries 单个 Vault 压缩包允许包含的最大条目数。
	maxVaultEntries = 5000
	// maxVaultBytes 单个 Vault 压缩包允许解压读取的最大总字节数（100 MiB）。
	maxVaultBytes = int64(100) << 20
)

// 预编译的 Obsidian 与标准 Markdown 图片引用匹配正则。
var (
	// reObsidianImg 匹配 Obsidian 嵌入图片语法 ![[路径]] 或 ![[路径|尺寸或别名]]。
	reObsidianImg = regexp.MustCompile(`!\[\[([^\]|]+)(?:\|[^\]]+)?\]\]`)
	// reMDImg 匹配标准 Markdown 图片语法 ![alt](target)。
	reMDImg = regexp.MustCompile(`!\[([^\]]*)\]\(([^)]+)\)`)
)

// LinkSyncFunc 用于导入结束后批量同步 [[WikiLink]] 双向链接。
type LinkSyncFunc func(ctx context.Context, actor space.Actor, docID uuid.UUID) (int, error)

// SetVaultDeps 注入 Obsidian Vault 导入所需的附件存储与双链同步函数。
func (s *Service) SetVaultDeps(store storage.Store, linkSync LinkSyncFunc) {
	// 保存附件存储实现引用，为 nil 时跳过图片转存。
	s.store = store
	// 保存双链同步回调，为 nil 时跳过导入后的双链重建。
	s.linkSync = linkSync
}

// RewriteObsidianImages 将 ![[img.png]] 与相对路径 ![](attachments/img.png) 重写为 /api/v1/assets/{id}。
func RewriteObsidianImages(md string, byPath, byBase map[string]string) string {
	// resolve 按归一化相对路径优先、文件名兜底的方式查找已转存附件的访问 URL。
	resolve := func(raw string) string {
		// 统一 Windows 反斜杠并去除首尾空白。
		cleaned := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
		// 去掉开头的相对当前目录前缀 ./。
		cleaned = strings.TrimPrefix(cleaned, "./")
		// 转为小写以支持大小写不敏感匹配。
		lower := strings.ToLower(cleaned)
		// 优先按完整相对路径命中。
		if u, ok := byPath[lower]; ok {
			return u
		}
		// 完整路径未命中时回退按基础文件名匹配。
		if u, ok := byBase[strings.ToLower(path.Base(cleaned))]; ok {
			return u
		}
		// 未找到匹配附件返回空字符串。
		return ""
	}
	// 先重写 Obsidian 专有嵌入图片语法 ![[...]]。
	out := reObsidianImg.ReplaceAllStringFunc(md, func(m string) string {
		// 提取括号内的图片路径捕获组。
		sub := reObsidianImg.FindStringSubmatch(m)
		// 未提取到有效路径时保持原文不变。
		if len(sub) < 2 {
			return m
		}
		// 命中已上传附件时改为标准 Markdown 图片引用并以文件名作为 alt 文本。
		if u := resolve(sub[1]); u != "" {
			return fmt.Sprintf("![%s](%s)", path.Base(sub[1]), u)
		}
		// 未命中附件时保留原语法。
		return m
	})
	// 再重写标准 Markdown 中引用本地相对路径的图片链接。
	out = reMDImg.ReplaceAllStringFunc(out, func(m string) string {
		// 提取 alt 文本与目标地址两个捕获组。
		sub := reMDImg.FindStringSubmatch(m)
		// 捕获组不完整时保留原文。
		if len(sub) < 3 {
			return m
		}
		// 去除目标地址首尾空白。
		target := strings.TrimSpace(sub[2])
		// 跳过外链与站内 API 地址，仅处理本地相对路径。
		if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "/api/") {
			return m
		}
		// 命中已上传附件时替换为站内附件 URL 并保留原 alt 文本。
		if u := resolve(target); u != "" {
			return fmt.Sprintf("![%s](%s)", sub[1], u)
		}
		// 未命中附件时保留原文。
		return m
	})
	// 返回重写后的 Markdown 文本。
	return out
}

// isImageExt 判断文件扩展名（含前导点号）是否属于支持转存的图片格式。
func isImageExt(ext string) bool {
	// 统一转小写后匹配受支持的位图格式。
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	// 其他扩展名一律视为非图片。
	return false
}

// ImportObsidianVault 导入 Obsidian Vault ZIP（保留目录层级、Frontmatter、相对图片与 [[WikiLink]]）。
func (s *Service) ImportObsidianVault(ctx context.Context, actor space.Actor, spaceID uuid.UUID, zipBytes []byte) ([]doc.Document, error) {
	// 校验操作者对目标空间具备写入权限。
	if err := s.requireWriteSpace(ctx, actor, spaceID); err != nil {
		return nil, err
	}
	// 基于内存字节创建 ZIP 读取器。
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	// 压缩包格式无效时返回错误。
	if err != nil {
		return nil, fmt.Errorf("invalid zip archive")
	}
	// 条目总数超出上限时拒绝导入以防范炸弹包。
	if len(zr.File) > maxVaultEntries {
		return nil, fmt.Errorf("vault zip exceeds entry limit")
	}

	// 累计已解压读取的总字节数。
	var total int64
	// 按归一化小写相对路径索引图片附件 URL。
	imgByPath := map[string]string{}
	// 按小写基础文件名索引图片附件 URL（兜底匹配）。
	imgByBase := map[string]string{}
	// mdEntry 暂存待创建的 Markdown 文件相对路径及其原始字节内容。
	type mdEntry struct {
		// relPath 压缩包内归一化后的相对路径。
		relPath string
		// data Markdown 文件原始字节内容。
		data []byte
	}
	// 收集第一遍扫描发现的所有 Markdown 文件。
	mds := []mdEntry{}

	// 第一遍遍历 ZIP：校验路径安全、转存图片附件并收集 Markdown 原文。
	for _, f := range zr.File {
		// 跳过目录条目（目录会在第二遍按文件路径按需创建）。
		if f.FileInfo().IsDir() {
			continue
		}
		// 统一斜杠并清理路径中的冗余片段。
		clean := path.Clean(strings.ReplaceAll(f.Name, `\`, "/"))
		// 忽略绝对路径、目录穿越路径及 Obsidian 内部配置目录 .obsidian。
		if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "..") || strings.Contains(clean, "/../") || strings.HasPrefix(clean, ".obsidian/") || strings.Contains(clean, "/.obsidian/") {
			continue
		}
		// 打开压缩包条目流。
		rc, err := f.Open()
		// 打开失败时跳过当前条目。
		if err != nil {
			continue
		}
		// 计算剩余可解压读取的字节预算。
		remaining := maxVaultBytes - total
		// 预算耗尽时关闭流并返回超限错误。
		if remaining <= 0 {
			_ = rc.Close()
			return nil, fmt.Errorf("vault zip exceeds size limit")
		}
		// 多读 1 字节用于精确检测是否超过总字节上限。
		raw, err := io.ReadAll(io.LimitReader(rc, remaining+1))
		// 读取完成立即关闭条目流。
		_ = rc.Close()
		// 读取错误时跳过当前条目。
		if err != nil {
			continue
		}
		// 累加本次解压字节数。
		total += int64(len(raw))
		// 累计字节数超出 100 MiB 上限时中止导入。
		if total > maxVaultBytes {
			return nil, fmt.Errorf("vault zip exceeds size limit")
		}

		// 提取并小写化文件扩展名。
		ext := strings.ToLower(filepath.Ext(clean))
		// 图片文件在已配置附件存储时转存至对象存储并登记 attachments 记录。
		if isImageExt(ext) && s.store != nil {
			// 将图片内容写入附件存储后端。
			key, size, detected, sErr := s.store.Save(ctx, bytes.NewReader(raw), path.Base(clean), "")
			// 存储成功后再写入附件元数据表。
			if sErr == nil {
				att, dErr := s.rt.Queries().CreateAttachment(ctx, dbgen.CreateAttachmentParams{
					SpaceID:     spaceID,
					Filename:    path.Base(clean),
					ContentType: detected,
					SizeBytes:   size,
					StorageKey:  key,
					CreatedBy:   actor.ID,
				})
				// 数据库记录创建成功后登记路径与文件名两种访问 URL 索引。
				if dErr == nil {
					url := "/api/v1/assets/" + att.ID.String()
					imgByPath[strings.ToLower(clean)] = url
					imgByBase[strings.ToLower(path.Base(clean))] = url
				} else {
					// 入库失败时尽力回滚删除已落盘的存储对象，避免产生孤儿文件。
					_ = s.store.Delete(key)
				}
			}
			continue
		}
		// 收集 Markdown 文件，等待所有图片 URL 就绪后再统一重写引用。
		if ext == ".md" || ext == ".markdown" {
			mds = append(mds, mdEntry{relPath: clean, data: raw})
		}
	}

	// 缓存相对目录路径到已创建文件夹文档 UUID 的映射，避免重复建目录。
	folderCache := map[string]uuid.UUID{}
	// ensureFolder 按给定相对目录逐级确保对应文件夹存在并返回最深层文件夹 ID。
	ensureFolder := func(dir string) *uuid.UUID {
		// 根目录或空目录直接挂载在空间根下（返回 nil）。
		if dir == "" || dir == "." {
			return nil
		}
		// 按 / 拆分多级目录段。
		parts := strings.Split(dir, "/")
		// 累积当前遍历到的相对目录路径。
		curPath := ""
		// 记录上一级父文件夹 ID。
		var parentID *uuid.UUID
		// 自顶向下逐级查找或创建文件夹。
		for _, seg := range parts {
			// 忽略空段或当前目录标记 .。
			if seg == "" || seg == "." {
				continue
			}
			// 拼接当前层级的完整相对路径。
			if curPath == "" {
				curPath = seg
			} else {
				curPath += "/" + seg
			}
			// 命中缓存时直接复用该文件夹 ID 作为下一级父节点。
			if id, ok := folderCache[curPath]; ok {
				pid := id
				parentID = &pid
				continue
			}
			// 未命中缓存时调用文档服务创建文件夹节点。
			created, err := s.docs.Create(ctx, actor, spaceID, doc.CreateInput{
				ParentID: parentID,
				IsFolder: true,
				Title:    seg,
				DocType:  "tech_doc",
			})
			// 创建失败时退回返回已成功创建的最近父文件夹 ID。
			if err != nil {
				return parentID
			}
			// 写入目录缓存并推进父文件夹指针。
			folderCache[curPath] = created.ID
			pid := created.ID
			parentID = &pid
		}
		// 返回最末级文件夹 ID。
		return parentID
	}

	// 预分配已创建文档结果切片。
	createdDocs := make([]doc.Document, 0, len(mds))
	// 第二遍遍历收集到的 Markdown 文件：建目录、重写图片、入库并发布。
	for _, entry := range mds {
		// 确保文档所在目录层级存在并取得父文件夹 ID。
		parentID := ensureFolder(path.Dir(entry.relPath))
		// 将文档中的 Obsidian 与相对路径图片引用重写为站内附件地址。
		rawMD := RewriteObsidianImages(string(entry.data), imgByPath, imgByBase)
		// 调用 Frontmatter 解析器处理头部元数据（当前保留原始 rawMD，不消费返回值）。
		_, _, _ = chunker.ParseFrontmatter(rawMD)
		// 去除文件扩展名后以文件名作为文档标题。
		title := strings.TrimSuffix(path.Base(entry.relPath), path.Ext(entry.relPath))
		// 创建类型为 tech_doc 的草稿文档。
		d, err := s.docs.Create(ctx, actor, spaceID, doc.CreateInput{
			ParentID:  parentID,
			Title:     title,
			DocType:   "tech_doc",
			ContentMd: rawMD,
		})
		// 单篇文档创建失败时跳过并继续处理其余文档。
		if err != nil {
			continue
		}
		// 将文档来源字段标记为 import（忽略非致命错误）。
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET source_type = 'import' WHERE id = $1`, d.ID)
		// 尝试立即发布文档，发布成功时以最新文档对象覆盖返回值。
		if pub, pErr := s.docs.Publish(ctx, actor, d.ID); pErr == nil {
			d = pub
		}
		// 收录导入成功的文档。
		createdDocs = append(createdDocs, d)
	}

	// 若已注入双链同步函数，则在全部文档创建完成后统一同步 [[WikiLink]] 双向链接。
	if s.linkSync != nil {
		for _, d := range createdDocs {
			_, _ = s.linkSync(ctx, actor, d.ID)
		}
	}
	// 返回本次成功导入的所有文档列表。
	return createdDocs, nil
}

// ImportObsidian 处理 POST /api/v1/spaces/{id}/import/obsidian。
func (h *Handler) ImportObsidian(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的目标空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间标识格式无效时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 解析 multipart 上传表单，内存缓冲上限为 100 MiB。
	if err := r.ParseMultipartForm(100 << 20); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "无法解析 Vault ZIP")
		return
	}
	// 获取表单字段 file 对应的 Vault ZIP 文件流。
	file, _, err := r.FormFile("file")
	// 缺少上传文件时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "MISSING_FILE", "请上传 Obsidian Vault .zip")
		return
	}
	// 确保函数返回时关闭上传文件流。
	defer file.Close()
	// 多读 1 字节以检测压缩包是否超出 maxVaultBytes（100 MiB）上限。
	raw, err := io.ReadAll(io.LimitReader(file, maxVaultBytes+1))
	// 读取失败或文件超限时返回 400。
	if err != nil || int64(len(raw)) > maxVaultBytes {
		httpx.Error(w, r, http.StatusBadRequest, "FILE_TOO_LARGE", "Vault 压缩包超出 100MB 上限")
		return
	}
	// 调用导入服务执行 Vault 解包、转存、建文档与双链同步。
	docs, err := h.svc.ImportObsidianVault(r.Context(), actorFrom(r), spaceID, raw)
	// 导入失败时记录结构化错误日志并返回 400。
	if err != nil {
		slog.Error("obsidian import error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "IMPORT_FAILED", "Obsidian Vault 导入失败")
		return
	}
	// 返回 201 状态码及导入文档数量与列表。
	httpx.Data(w, http.StatusCreated, map[string]any{"count": len(docs), "documents": docs})
}
