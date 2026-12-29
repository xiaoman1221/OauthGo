package utils

import "regexp"

// emailPat 宽松邮箱格式（与前端一致）：不含空白、必须含 @ 与域名点
var emailPat = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// phonePat 中国大陆手机号（与前端一致）
var phonePat = regexp.MustCompile(`^1\d{10}$`)

// schemePat RFC 3986 scheme：字母开头，仅字母/数字/+/./-
var schemePat = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.\-]*$`)

// IsValidEmail 宽松校验邮箱格式
func IsValidEmail(s string) bool {
	return emailPat.MatchString(s)
}

// IsValidPhone 校验中国大陆手机号格式
func IsValidPhone(s string) bool {
	return phonePat.MatchString(s)
}

// IsValidScheme 校验自定义 URL scheme（用于移动端/PC scheme 回跳）
func IsValidScheme(s string) bool {
	return schemePat.MatchString(s)
}
