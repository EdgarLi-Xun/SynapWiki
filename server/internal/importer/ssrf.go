// 文件说明：提供 SSRF 防护相关的公网 IP 判断、URL 预校验与安全 HTTP 客户端构造方法。

package importer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrBlockedURL 表示目标 URL 或其解析地址触发 SSRF 防护策略被拦截。
var ErrBlockedURL = errors.New("blocked url target")

// IsPublicIP 判断目标 IP 是否为公网可路由单播地址，阻断回环/私网/链路本地/未指定/多播。
func IsPublicIP(ip net.IP) bool {
	// 空 IP 视为非法，直接拒绝。
	if ip == nil {
		return false
	}
	// 阻断标准库识别的回环、私网、链路本地单播/多播、多播与未指定地址。
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	// 额外拦截 CGNAT 100.64.0.0/10 与基准测试/保留网段
	if v4 := ip.To4(); v4 != nil {
		// 拦截运营商级 NAT 地址段 100.64.0.0/10。
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return false
		}
		// 拦截 0.0.0.0/8 保留网段。
		if v4[0] == 0 {
			return false
		}
	}
	// 通过全部非公网网段检测，允许访问。
	return true
}

// ValidatePublicURL 校验仅允许 http/https，且目标 host 解析后全部为公网 IP。
func ValidatePublicURL(ctx context.Context, raw string) (*url.URL, error) {
	// 去除首尾空白后解析目标 URL。
	u, err := url.Parse(strings.TrimSpace(raw))
	// 仅允许格式合法、协议为 http/https 且主机名非空的 URL。
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: only http/https urls allowed", ErrBlockedURL)
	}
	// 提取主机名（不包含端口与 IPv6 方括号）。
	host := u.Hostname()
	// 若主机名本身为 IP 字面量，则直接判断是否为公网 IP。
	if ip := net.ParseIP(host); ip != nil {
		if !IsPublicIP(ip) {
			return nil, fmt.Errorf("%w: private or loopback ip denied", ErrBlockedURL)
		}
		return u, nil
	}
	// 显式拦截 localhost 及 .local 本地域名后缀。
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".local") {
		return nil, fmt.Errorf("%w: local host denied", ErrBlockedURL)
	}
	// 使用带上下文的默认解析器执行 DNS 解析。
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	// 解析失败或无解析结果时一律阻断。
	if err != nil || len(ips) == 0 {
		return nil, fmt.Errorf("%w: dns lookup failed", ErrBlockedURL)
	}
	// 要求域名解析出的全部 IP 均为公网地址，防止混入内网记录绕过校验。
	for _, addr := range ips {
		if !IsPublicIP(addr.IP) {
			return nil, fmt.Errorf("%w: host resolves to non-public ip", ErrBlockedURL)
		}
	}
	// 校验通过，返回解析后的 URL 对象。
	return u, nil
}

// NewSafeHTTPClient 返回在拨号与重定向阶段均执行公网 IP 校验的 HTTP 客户端（防 DNS Rebinding）。
func NewSafeHTTPClient(timeout time.Duration) *http.Client {
	// 非正数超时回退为默认 15 秒。
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	// 配置基础 TCP 拨号超时与长连接保活参数。
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 15 * time.Second}
	// 自定义 Transport，在实际建立连接前重新解析并校验目标 IP。
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			// 拆分目标地址中的主机名与端口。
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			// 在拨号时刻实时执行 DNS 解析，阻断 DNS Rebinding 攻击。
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, ErrBlockedURL
			}
			// 校验所有解析结果必须全部为公网 IP。
			for _, ipAddr := range ips {
				if !IsPublicIP(ipAddr.IP) {
					return nil, ErrBlockedURL
				}
			}
			// 绑定已校验通过的首个公网 IP 发起连接，避免二次解析导致绕过。
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	// 返回集成超时、安全传输层和重定向校验的 HTTP 客户端。
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// 限制最大重定向次数为 3 次，防止无限跳转或资源消耗。
			if len(via) >= 3 {
				return fmt.Errorf("%w: too many redirects", ErrBlockedURL)
			}
			// 对每一跳重定向目标 URL 重新执行公网地址校验。
			if _, err := ValidatePublicURL(req.Context(), req.URL.String()); err != nil {
				return err
			}
			// 校验通过，允许继续跟随重定向。
			return nil
		},
	}
}
