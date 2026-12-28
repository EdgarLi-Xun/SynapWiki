// 本文件提供附件下载响应头、Range 输出与公开元信息组装等可复用辅助方法。
package asset

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
)

// FormatDisposition 生成符合 RFC 5987 的 Content-Disposition，避免中文文件名乱码与响应头注入。
func FormatDisposition(filename, contentType string, forceDownload bool) string {
	// 清洗文件名中的控制字符与引号，防止拆分响应头。
	safe := sanitizeDispositionName(filename)
	if safe == "" {
		safe = "download"
	}
	// 非安全内联类型或显式 download=1 时强制附件下载。
	disp := "inline"
	if forceDownload || !storage.IsInlineSafe(contentType) {
		disp = "attachment"
	}
	// ASCII 回退名仅保留可见 ASCII，其余替换为下划线。
	fallback := asciiFallbackName(safe)
	encoded := url.PathEscape(safe)
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, disp, fallback, encoded)
}

// ServeStoredFile 优先使用 ServeContent 输出可定位文件，从而支持 Range 与条件请求。
func ServeStoredFile(w http.ResponseWriter, r *http.Request, store storage.Store, storageKey, filename, contentType, cacheControl string) error {
	// 能打开可定位文件时走标准 ServeContent。
	if seekable, ok := store.(storage.SeekableStore); ok {
		file, detected, err := seekable.OpenSeekable(storageKey)
		if err != nil {
			return err
		}
		defer file.Close()
		if contentType == "" {
			contentType = detected
		}
		writeAssetHeaders(w, r, filename, contentType, cacheControl)
		modTime := time.Time{}
		if info, statErr := file.Stat(); statErr == nil {
			modTime = info.ModTime()
		}
		http.ServeContent(w, r, filename, modTime, file)
		return nil
	}

	// 不具备 Seek 能力时回退为整文件拷贝。
	rc, detected, err := store.Open(storageKey)
	if err != nil {
		return err
	}
	defer rc.Close()
	if contentType == "" {
		contentType = detected
	}
	writeAssetHeaders(w, r, filename, contentType, cacheControl)
	_, _ = io.Copy(w, rc)
	return nil
}

// writeAssetHeaders 写入内容类型、防嗅探、缓存策略与 Content-Disposition。
func writeAssetHeaders(w http.ResponseWriter, r *http.Request, filename, contentType, cacheControl string) {
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if cacheControl != "" {
		w.Header().Set("Cache-Control", cacheControl)
	}
	forceDownload := r.URL.Query().Get("download") == "1"
	w.Header().Set("Content-Disposition", FormatDisposition(filename, contentType, forceDownload))
}

// sanitizeDispositionName 去掉路径、控制字符与引号，避免 Content-Disposition 注入。
func sanitizeDispositionName(raw string) string {
	base := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	var b strings.Builder
	for _, r := range base {
		if r < 32 || r == 127 || r == '"' || r == '\\' {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// asciiFallbackName 生成仅含 ASCII 的 filename 回退值。
func asciiFallbackName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r > unicode.MaxASCII || r < 32 || r == '"' || r == '\\' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "download"
	}
	return out
}

// FileModTime 读取可定位文件的修改时间；失败时返回零值。
func FileModTime(file *os.File) time.Time {
	if file == nil {
		return time.Time{}
	}
	info, err := file.Stat()
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
