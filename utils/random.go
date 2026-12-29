package utils

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"strings"
)

// RandomString 生成指定长度的随机十六进制字符串（长度为 n）
func RandomString(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, (n+1)/2)
	if _, err := rand.Read(b); err != nil {
		// RandomString is used for credentials and one-time tokens. Returning a
		// partially initialized buffer would silently downgrade their security.
		// Fail closed; callers in request handlers are covered by Gin recovery.
		panic("crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)[:n]
}

// RandomBytes 生成 n 字节的密码学随机数；失败时 panic（与 RandomString 同策略，fail closed）
func RandomBytes(n int) []byte {
	if n <= 0 {
		return nil
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return b
}

// MD5 计算字符串 MD5 值（小写十六进制）。
// 注意：仅用于彩虹聚合登录协议 / REST 接口的服务端签名（ComputeSign）——
// 该签名算法由彩虹协议规范固定为 MD5，属于兼容性要求，并非安全用途，不可更换算法。
func MD5(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ExtractDomain 从字符串中提取并规整域名（小写、去除协议/路径/端口），非法时返回空串
func ExtractDomain(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return ""
	}
	// 校验：各标签非空且仅含字母/数字/连字符
	labels := strings.Split(host, ".")
	if len(labels) < 2 && host != "localhost" {
		return ""
	}
	for _, label := range labels {
		if label == "" {
			return ""
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return ""
			}
		}
	}
	return host
}
