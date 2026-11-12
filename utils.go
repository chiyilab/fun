package fun

import (
	"net"
	"strings"

	"github.com/valyala/fasthttp"
)

// clientIP 解析客户端真实 IP。
// 优先级：X-Forwarded-For > X-Real-IP > RemoteAddr。
// 部署在反向代理（nginx 等）后时由代理写入这两个头；
// 直连无代理头时回退到连接对端地址
func clientIP(ctx *fasthttp.RequestCtx) string {
	// 1. X-Forwarded-For 从右往左跳过私网段，取最右的公网 IP：
	// 代理逐跳向右追加，最右段是自己的内网代理（dokploy/docker 网段），
	// 跳过它得到的是最贴近可信代理链的客户端地址；左段可被客户端伪造，不可取
	if xff := string(ctx.Request.Header.Peek("X-Forwarded-For")); xff != "" {
		if ip := rightmostPublic(xff); ip != "" {
			return toLoopback(ip)
		}
		// 全是私网段（纯内网调用）：取最左段，最贴近原始调用方
		if ip := firstNonEmpty(xff); ip != "" {
			return toLoopback(ip)
		}
	}

	// 2. X-Real-IP（通常由 nginx 设置）
	if ip := strings.TrimSpace(string(ctx.Request.Header.Peek("X-Real-IP"))); ip != "" {
		return toLoopback(ip)
	}

	// 3. 回退到连接对端地址；无对端或未指定地址（0.0.0.0，测试/直驱场景）按本机处理
	if remote := ctx.RemoteIP(); remote != nil && !remote.IsUnspecified() {
		return toLoopback(remote.String())
	}
	return "127.0.0.1"
}

// firstNonEmpty 取 X-Forwarded-For 中第一个非空段
func firstNonEmpty(xff string) string {
	for _, p := range strings.Split(xff, ",") {
		if ip := strings.TrimSpace(p); ip != "" {
			return ip
		}
	}
	return ""
}

// rightmostPublic 从右往左取第一个公网 IP；没有公网段返回空
func rightmostPublic(xff string) string {
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ip := strings.TrimSpace(parts[i])
		if ip == "" {
			continue
		}
		if parsed := net.ParseIP(ip); parsed != nil && isPublic(parsed) {
			return ip
		}
	}
	return ""
}

// isPublic 非私网/回环/链路本地/未指定地址视为公网
func isPublic(ip net.IP) bool {
	return !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsUnspecified()
}

// toLoopback 回环地址统一返回 127.0.0.1，其余原样返回
func toLoopback(ip string) string {
	if parsed := net.ParseIP(ip); parsed != nil && parsed.IsLoopback() {
		return "127.0.0.1"
	}
	return ip
}
