// 本文件属于 middleware 包，提供基础 Web 安全响应头注入与基于 Origin/Referer 的 CSRF 防护中间件。

package middleware

import (
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/synapwiki/synapwiki/server/internal/httpx"
)

// SecurityHeaders 注入基础 Web 安全响应头。
// CSP 采用兼容 Vite / Zero-FOUC 内联启动脚本 / Shiki / Mermaid / KaTeX 的保守基线，防止点击劫持与对象注入。
func SecurityHeaders(cookieSecure bool) func(http.Handler) http.Handler {
	// 返回标准中间件包装函数。
	return func(next http.Handler) http.Handler {
		// 返回写入安全响应头的 HTTP 处理器。
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 获取响应头引用以便按缺失情况填充默认值。
			h := w.Header()
			// 禁止浏览器 MIME 类型嗅探。
			if h.Get("X-Content-Type-Options") == "" {
				h.Set("X-Content-Type-Options", "nosniff")
			}
			// 禁止页面被任意 frame/iframe 嵌入，防御点击劫持。
			if h.Get("X-Frame-Options") == "" {
				h.Set("X-Frame-Options", "DENY")
			}
			// 跨源请求仅发送源站信息，同源发送完整 URL。
			if h.Get("Referrer-Policy") == "" {
				h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
			}
			// 默认禁用摄像头、麦克风与地理位置权限。
			if h.Get("Permissions-Policy") == "" {
				h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
			}
			// 注入基线 CSP：禁止被嵌入、禁止插件对象并限制 base URI 为同源。
			if h.Get("Content-Security-Policy") == "" {
				h.Set("Content-Security-Policy", "frame-ancestors 'none'; object-src 'none'; base-uri 'self'")
			}
			// 仅在启用 Secure Cookie（HTTPS 部署）时附加 HSTS 响应头。
			if cookieSecure && h.Get("Strict-Transport-Security") == "" {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			// 将请求继续交给下游处理器处理。
			next.ServeHTTP(w, r)
		})
	}
}

// CSRFProtect 对依赖 Cookie 鉴权的状态变更请求校验 Origin/Referer 同源性（放行 Bearer 与外部 Webhook/Bot）。
func CSRFProtect(trustedOrigins []string) func(http.Handler) http.Handler {
	// 预先规范化可信来源列表，构建 O(1) 查询集合。
	allowed := make(map[string]bool, len(trustedOrigins))
	// 遍历配置中的每个原始来源字符串。
	for _, raw := range trustedOrigins {
		// 规范化协议、大小写与默认端口。
		norm := normalizeOrigin(raw)
		// 仅将合法非空来源加入白名单集合。
		if norm != "" {
			allowed[norm] = true
		}
	}
	// 返回标准中间件包装函数。
	return func(next http.Handler) http.Handler {
		// 返回执行 CSRF 来源校验的 HTTP 处理器。
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 安全只读方法（GET/HEAD/OPTIONS/TRACE）直接放行。
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
				next.ServeHTTP(w, r)
				return
			}
			// 外部 Webhook 与 Bot 回调接口由各自签名机制鉴权，跳过 CSRF 校验。
			if strings.HasPrefix(r.URL.Path, "/api/v1/webhooks/") || strings.HasPrefix(r.URL.Path, "/api/v1/bots/") {
				next.ServeHTTP(w, r)
				return
			}
			// 显式携带 Bearer 令牌的请求不受浏览器 Cookie 自动附带影响，直接放行。
			if bearerToken(r) != "" {
				next.ServeHTTP(w, r)
				return
			}
			// 检查请求是否携带访问令牌或刷新令牌 Cookie。
			_, errAccess := r.Cookie(CookieAccess)
			_, errRefresh := r.Cookie(CookieRefresh)
			// 两种鉴权 Cookie 均不存在时无需 CSRF 防护，直接放行。
			if errAccess != nil && errRefresh != nil {
				next.ServeHTTP(w, r)
				return
			}
			// 读取浏览器上报的 Sec-Fetch-Site 并统一转为小写去空格。
			secFetchSite := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
			// 浏览器明确标识同源请求时直接放行。
			if secFetchSite == "same-origin" {
				next.ServeHTTP(w, r)
				return
			}
			// 优先读取 Origin 请求头作为请求来源。
			origin := strings.TrimSpace(r.Header.Get("Origin"))
			// 缺失 Origin 时尝试从 Referer URL 提取 scheme://host。
			if origin == "" {
				// 读取并清洗 Referer 请求头。
				if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
					// 解析 Referer URL，协议与主机均非空时拼出源地址。
					if u, err := url.Parse(ref); err == nil && u.Scheme != "" && u.Host != "" {
						origin = u.Scheme + "://" + u.Host
					}
				}
			}
			// Origin 与 Referer 均为空（如非浏览器客户端或剥离策略）时放行。
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}
			// 取 X-Forwarded-Host 逗号列表的首个主机名用于反代场景比对。
			xfh := firstForwardedHost(r.Header.Get("X-Forwarded-Host"))
			// 当浏览器已明确标记 cross-site 或 same-site 时禁止用 X-Forwarded-Host 放行，防跨站伪造。
			allowXFH := secFetchSite != "cross-site" && secFetchSite != "same-site"
			// 校验请求来源是否在白名单内或与当前请求主机同源。
			if !isTrustedOrigin(origin, r.Host, xfh, allowXFH, allowed) {
				// 记录 CSRF 拦截告警日志与关键诊断头信息。
				slog.Warn("csrf rejected",
					"path", r.URL.Path,
					"origin", origin,
					"host", r.Host,
					"xfh", xfh,
					"sec_fetch_site", secFetchSite,
					"request_id", httpx.RequestIDFrom(r),
				)
				// 返回 403 跨站请求被拒绝错误并终止请求链。
				httpx.Error(w, r, http.StatusForbidden, "CSRF_REJECTED", "跨站请求已被拒绝")
				return
			}
			// 来源校验通过，放行给下游处理器。
			next.ServeHTTP(w, r)
		})
	}
}

// isTrustedOrigin 判断来源 origin 是否命中可信白名单或与请求 Host / 转发 Host 同源。
func isTrustedOrigin(origin, reqHost, forwardedHost string, allowXFH bool, allowed map[string]bool) bool {
	// 拒绝沙箱 iframe 或本地文件等产生的 "null" 来源。
	if strings.EqualFold(origin, "null") {
		return false
	}
	// 规范化 origin 字符串。
	norm := normalizeOrigin(origin)
	// 非法或非 HTTP(S) 来源直接拒绝。
	if norm == "" {
		return false
	}
	// 命中显式配置的可信来源白名单时放行。
	if allowed[norm] {
		return true
	}
	// 解析规范化后的来源 URL 以提取协议和主机。
	u, err := url.Parse(norm)
	// 解析失败或主机为空时拒绝。
	if err != nil || u.Host == "" {
		return false
	}
	// 去除来源主机的协议默认端口，统一比较口径。
	originHost := stripDefaultPort(u.Scheme, u.Host)
	// 与当前请求 Host 一致时视为同源并放行。
	if originHost == stripDefaultPort(u.Scheme, reqHost) {
		return true
	}
	// 允许且存在 X-Forwarded-Host 时，与首个转发主机一致也视为同源。
	if allowXFH && forwardedHost != "" && originHost == stripDefaultPort(u.Scheme, forwardedHost) {
		return true
	}
	// 均不匹配时返回不可信。
	return false
}

// firstForwardedHost 从可能以逗号分隔的 X-Forwarded-Host 头中提取首个主机名。
func firstForwardedHost(raw string) string {
	// 空值直接返回空字符串。
	if raw == "" {
		return ""
	}
	// 截取首个逗号前的主机项。
	first := strings.Split(raw, ",")[0]
	// 去除首尾空白后返回。
	return strings.TrimSpace(first)
}

// stripDefaultPort 将主机名标准化为小写，并移除对应协议的默认端口（http:80、https:443）。
func stripDefaultPort(scheme, rawHost string) string {
	// 去除空白并统一转为小写。
	h := strings.ToLower(strings.TrimSpace(rawHost))
	// 空值直接返回空字符串。
	if h == "" {
		return ""
	}
	// 尝试分离主机与端口；若无端口则直接返回规范化后的主机字符串。
	host, port, err := net.SplitHostPort(h)
	if err != nil {
		return h
	}
	// 当端口为 http 的 80 或 https 的 443 默认端口时省去端口号。
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		// IPv6 地址含冒号，需重新加上方括号。
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}
		// IPv4 或域名直接返回主机名。
		return host
	}
	// 非默认端口则保留 host:port 格式（IPv6 自动带方括号）。
	return net.JoinHostPort(host, port)
}

// normalizeOrigin 将原始 URL 规范化为 "scheme://host[:non-default-port]"，仅允许 http/https。
func normalizeOrigin(raw string) string {
	// 去空白后解析 URL。
	u, err := url.Parse(strings.TrimSpace(raw))
	// 解析失败、协议非 http/https 或缺少主机时返回空字符串。
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	// 协议统一转为小写。
	scheme := strings.ToLower(u.Scheme)
	// 拼接规范化协议与去默认端口后的主机名。
	return scheme + "://" + stripDefaultPort(scheme, u.Host)
}
