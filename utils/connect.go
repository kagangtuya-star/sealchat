package utils

import (
	"fmt"
	"net/url"
	"strings"
)

// NormalizeConnectPublicURL 接受包含部署前缀的公开地址；空值使用当前访问地址。
func NormalizeConnectPublicURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil ||
		(u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.ForceQuery ||
		strings.Contains(raw, "#") || strings.Contains(u.Host, ";") {
		return "", fmt.Errorf("Connect 对外地址需为完整的 HTTP/HTTPS 地址，可包含部署前缀，不能包含账号、查询参数或 #")
	}
	return strings.TrimRight(u.String(), "/"), nil
}
