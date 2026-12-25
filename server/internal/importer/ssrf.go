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

var ErrBlockedURL = errors.New("blocked url target")

// IsPublicIP 判断目标 IP 是否为公网可路由单播地址，阻断回环/私网/链路本地/未指定/多播。
func IsPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	// 额外拦截 CGNAT 100.64.0.0/10 与基准测试/保留网段
	if v4 := ip.To4(); v4 != nil {
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return false
		}
		if v4[0] == 0 {
			return false
		}
	}
	return true
}

// ValidatePublicURL 校验仅允许 http/https，且目标 host 解析后全部为公网 IP。
func ValidatePublicURL(ctx context.Context, raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: only http/https urls allowed", ErrBlockedURL)
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if !IsPublicIP(ip) {
			return nil, fmt.Errorf("%w: private or loopback ip denied", ErrBlockedURL)
		}
		return u, nil
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".local") {
		return nil, fmt.Errorf("%w: local host denied", ErrBlockedURL)
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return nil, fmt.Errorf("%w: dns lookup failed", ErrBlockedURL)
	}
	for _, addr := range ips {
		if !IsPublicIP(addr.IP) {
			return nil, fmt.Errorf("%w: host resolves to non-public ip", ErrBlockedURL)
		}
	}
	return u, nil
}

// NewSafeHTTPClient 返回在拨号与重定向阶段均执行公网 IP 校验的 HTTP 客户端（防 DNS Rebinding）。
func NewSafeHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 15 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, ErrBlockedURL
			}
			for _, ipAddr := range ips {
				if !IsPublicIP(ipAddr.IP) {
					return nil, ErrBlockedURL
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("%w: too many redirects", ErrBlockedURL)
			}
			if _, err := ValidatePublicURL(req.Context(), req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}
