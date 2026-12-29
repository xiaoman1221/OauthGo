package services

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/providers"
	"OauthGo/utils"
)

// App 模式常量
const (
	ModeRainbow = "rainbow" // 仅彩虹聚合登录协议
	ModeREST    = "rest"    // 仅 REST 风格接口
	ModeOAuth2  = "oauth2"  // 仅标准 OAuth2 / OIDC 授权服务器协议
	ModeCompat  = "compat"  // 兼容（两种接口均支持）
)

// App 平台常量
const (
	PlatformWeb       = "web"        // Web：现有 http(s) 回跳
	PlatformIOS       = "ios"        // iOS：scheme 回跳 + SDK
	PlatformAndroid   = "android"    // Android：scheme 回跳 + SDK
	PlatformHarmonyOS = "harmonyos"  // HarmonyOS：scheme 回跳 + SDK
	PlatformPC        = "pc"         // PC：设备码登录为主，可选 scheme 唤起
)

// platformSet 全部合法平台取值
var platformSet = map[string]bool{
	PlatformWeb:       true,
	PlatformIOS:       true,
	PlatformAndroid:   true,
	PlatformHarmonyOS: true,
	PlatformPC:        true,
}

// schemePlatforms 支持 scheme:// 回跳的平台（iOS / Android / HarmonyOS / PC）
var schemePlatforms = map[string]bool{
	PlatformIOS:       true,
	PlatformAndroid:   true,
	PlatformHarmonyOS: true,
	PlatformPC:        true,
}

// rainbowPlatforms 彩虹聚合协议可用平台（协议强依赖网页跳转与域名白名单，仅 Web）
var rainbowPlatforms = map[string]bool{PlatformWeb: true}

// ValidPlatform 校验平台取值
func ValidPlatform(p string) bool {
	return platformSet[p]
}

// ValidPlatforms 校验平台集合：至少一项且全部合法，去空格去重
func ValidPlatforms(list []string) ([]string, bool) {
	out := make([]string, 0, len(list))
	seen := map[string]bool{}
	for _, p := range list {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		if !platformSet[p] {
			return nil, false
		}
		seen[p] = true
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// AppPlatforms 读取应用服务平台集合；存量数据（platforms 为空）回退为单平台 [platform]
func AppPlatforms(app *models.App) []string {
	var list []string
	if app.Platforms != "" {
		_ = json.Unmarshal([]byte(app.Platforms), &list)
	}
	if len(list) == 0 && app.Platform != "" {
		list = []string{app.Platform}
	}
	return list
}

// AppSupportsScheme 应用（任一平台）是否支持 scheme:// 回跳
func AppSupportsScheme(app *models.App) bool {
	for _, p := range AppPlatforms(app) {
		if schemePlatforms[p] {
			return true
		}
	}
	return false
}

// AppSupportsRainbow 应用（任一平台）是否支持彩虹协议（协议强依赖网页跳转，仅 Web）
func AppSupportsRainbow(app *models.App) bool {
	for _, p := range AppPlatforms(app) {
		if rainbowPlatforms[p] {
			return true
		}
	}
	return false
}

// AppHasNonWebPlatform 应用是否包含非 Web 平台（决定 scheme 登记是否必填）
func AppHasNonWebPlatform(app *models.App) bool {
	for _, p := range AppPlatforms(app) {
		if p != PlatformWeb {
			return true
		}
	}
	return false
}

// PlatformsToJSON 平台集合 → JSON 存储
func PlatformsToJSON(list []string) string {
	if list == nil {
		list = []string{}
	}
	b, _ := json.Marshal(list)
	return string(b)
}

// PlatformSupportsScheme 平台是否支持 scheme:// 回跳
func PlatformSupportsScheme(p string) bool {
	return schemePlatforms[p]
}

// PlatformSupportsRainbow 平台是否支持彩虹协议
func PlatformSupportsRainbow(p string) bool {
	return rainbowPlatforms[p]
}

// NormalizeSchemes 规整自定义 scheme 白名单：按换行/逗号/分号/空格分隔，
// 小写去重并校验格式（RFC 3986 scheme）。scheme 本身不含 "://"。
func NormalizeSchemes(raw string) (string, string) {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == ',' || r == ';' || r == ' ' || r == '，' || r == '；'
	})
	seen := map[string]bool{}
	list := make([]string, 0, len(parts))
	for _, p := range parts {
		s := strings.ToLower(strings.TrimSpace(p))
		s = strings.TrimSuffix(s, "://")
		if s == "" {
			continue
		}
		if !utils.IsValidScheme(s) {
			return "", "自定义 scheme 不合法: " + p
		}
		if !seen[s] {
			seen[s] = true
			list = append(list, s)
		}
	}
	return strings.Join(list, "\n"), ""
}

// AppSchemes 读取应用的自定义 scheme 白名单
func AppSchemes(app *models.App) []string {
	out := make([]string, 0, 4)
	for _, line := range strings.Split(app.Schemes, "\n") {
		if s := strings.ToLower(strings.TrimSpace(line)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// IsSchemeRedirectURI 判断回调地址是否为自定义 scheme（非 http/https）
func IsSchemeRedirectURI(redirectURI string) bool {
	u, err := url.Parse(strings.TrimSpace(redirectURI))
	if err != nil || u.Scheme == "" {
		return false
	}
	s := strings.ToLower(u.Scheme)
	return s != "http" && s != "https"
}

// ValidSchemeRedirect 校验自定义 scheme 回调地址：
//   - 应用平台集合须包含支持 scheme 回跳的平台（iOS / Android / HarmonyOS / PC）；
//   - scheme 必须已登记在应用的白名单内。
//
// 落点 path 不做限制：scheme 只能把用户带回本 App，登记 scheme 即授权其全部回跳路径。
func ValidSchemeRedirect(app *models.App, redirectURI string) bool {
	if !AppSupportsScheme(app) {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(redirectURI))
	if err != nil || u.Scheme == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "http" || scheme == "https" {
		return false
	}
	for _, s := range AppSchemes(app) {
		if s == scheme {
			return true
		}
	}
	return false
}

// ValidAppRedirect 校验应用的回跳地址：http(s) 走域名白名单（Web 语义），
// 自定义 scheme 走 scheme 白名单（移动端 / PC 语义）。
func ValidAppRedirect(app *models.App, redirectURI string) bool {
	if IsSchemeRedirectURI(redirectURI) {
		return ValidSchemeRedirect(app, redirectURI)
	}
	return ValidateRedirect(redirectURI, app)
}

// rainbowTypeMap 彩虹聚合登录类型 -> 平台 provider name
// 参考彩虹官方文档（u.cccyun.cc/doc.php）：qq / wx / alipay / sina / baidu / douyin / dingtalk / gitee / wework ...
var rainbowTypeMap = map[string]string{
	"qq":       "qq",
	"wx":       "wechat",
	"alipay":   "alipay",
	"sina":     "weibo",
	"baidu":    "baidu",
	"douyin":   "douyin",
	"dingtalk": "dingtalk",
	"gitee":    "gitee",
	"wework":   "wecom",
}

var providerToRainbowType = func() map[string]string {
	m := make(map[string]string, len(rainbowTypeMap))
	for k, v := range rainbowTypeMap {
		m[v] = k
	}
	return m
}()

// ResolveType 解析登录类型为 provider name。
// rainbow 模式按彩虹类型名映射；rest 模式直接使用 provider name；compat 两种都尝试。
func ResolveType(typeName, mode string) (providerName string, ok bool) {
	if typeName == "" {
		return "", false
	}
	if mode == ModeREST || mode == ModeOAuth2 {
		_, ok := providers.FindMeta(typeName)
		return typeName, ok
	}
	if p, exists := rainbowTypeMap[typeName]; exists {
		return p, true
	}
	if mode == ModeCompat {
		if _, ok := providers.FindMeta(typeName); ok {
			return typeName, true
		}
	}
	return "", false
}

// RainbowTypeName 返回 provider name 对应的彩虹类型名（无对应时返回 provider name 本身）
func RainbowTypeName(providerName string) string {
	if t, ok := providerToRainbowType[providerName]; ok {
		return t
	}
	return providerName
}

// AppSession 一次应用授权登录会话
type AppSession struct {
	AppID       string
	Provider    string
	Type        string // 请求中的类型名（与协议一致）
	RedirectURI string
}

// GetAppByID 按 appid 查找启用中的应用
func GetAppByID(appID string) (*models.App, error) {
	if appID == "" {
		return nil, errors.New("缺少 appid")
	}
	var app models.App
	if err := database.DB.Where("app_id = ? AND status = ?", appID, 1).First(&app).Error; err != nil {
		return nil, errors.New("应用不存在或已禁用")
	}
	return &app, nil
}

// AppSupportsType 判断应用是否支持该类型（provider name）
func AppSupportsType(app *models.App, providerName string) bool {
	var types []string
	if err := json.Unmarshal([]byte(app.Types), &types); err != nil {
		return false
	}
	for _, t := range types {
		if t == providerName {
			return true
		}
	}
	return false
}

// NormalizeDomains 规整回调白名单域名列表：按换行/逗号/分号/空格分隔，去重并校验。
// 返回规范化后的字符串（每行一个域名）与错误信息。
func NormalizeDomains(raw string) (string, string) {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == ',' || r == ';' || r == ' ' || r == '，' || r == '；'
	})
	seen := map[string]bool{}
	list := make([]string, 0, len(parts))
	for _, p := range parts {
		d := utils.ExtractDomain(p)
		if d == "" {
			return "", "回调域名不合法: " + p
		}
		if !seen[d] {
			seen[d] = true
			list = append(list, d)
		}
	}
	return strings.Join(list, "\n"), ""
}

// ValidateRedirect 校验回跳地址是否在白名单域名内（区分子域名）。
// 域名匹配规则：redirect_uri 的 host 等于白名单域名，或以「.域名」结尾（即其子域名）。
//
// 未配置白名单时一律拒绝：早期版本在这里 return true，等于任何注册用户建一个
// 空白名单应用就能构造「平台认可」的开放重定向（授权码也会被送到任意外部站点）。
// 需要放行时请在应用里显式配置回调域名。
func ValidateRedirect(redirectURI string, app *models.App) bool {
	if redirectURI == "" {
		return false
	}
	u, err := url.Parse(redirectURI)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return false
	}
	domains := []string{}
	for _, line := range strings.Split(app.Domains, "\n") {
		line = strings.ToLower(strings.TrimSpace(line))
		if line != "" {
			domains = append(domains, line)
		}
	}
	if len(domains) == 0 {
		return false
	}
	for _, d := range domains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// VerifySign 校验服务端签名。
// 签名规则：将除 sign 外的所有参数按 key 升序排列为 k1=v1&k2=v2，拼接 &key=AppKey 后取 MD5。
func VerifySign(params map[string]string, appKey, sign string) bool {
	if sign == "" || appKey == "" {
		return false
	}
	expect := ComputeSign(params, appKey)
	// 恒定时间比较，避免基于时长的签名猜测
	return subtle.ConstantTimeCompare([]byte(sign), []byte(expect)) == 1
}

// ComputeSign 计算签名
func ComputeSign(params map[string]string, appKey string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "sign" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}
	raw := strings.Join(parts, "&") + "&key=" + appKey
	return utils.MD5(raw)
}

// IssueLoginCode 为用户认证结果签发一次性授权码（code）
func IssueLoginCode(appID, typeName, providerName string, info *providers.UserInfo, ip string) (*models.LoginCode, error) {
	code := strings.ToUpper(utils.RandomString(24))
	record := models.LoginCode{
		Code:        code,
		AppID:       appID,
		Type:        typeName,
		Provider:    providerName,
		OpenID:      info.OpenID,
		UnionID:     info.UnionID,
		Nickname:    info.Nickname,
		Avatar:      info.Avatar,
		Email:       info.Email,
		Gender:      extraString(info.Extra, "gender"),
		Location:    extraString(info.Extra, "location"),
		AccessToken: info.AccessToken,
		IP:          ip,
		ExpiresAt:   time.Now().Add(10 * time.Minute),
	}
	if err := database.DB.Create(&record).Error; err != nil {
		return nil, err
	}
	return &record, nil
}

// ExchangeCode 使用授权码换取用户信息（一次性，成功后标记已使用）
func ExchangeCode(appID, code string) (*models.LoginCode, error) {
	if code == "" {
		return nil, errors.New("缺少 code")
	}
	var record models.LoginCode
	if err := database.DB.Where("code = ? AND app_id = ?", code, appID).First(&record).Error; err != nil {
		return nil, errors.New("code 无效")
	}
	if record.Used {
		return nil, errors.New("code 已使用")
	}
	if time.Now().After(record.ExpiresAt) {
		return nil, errors.New("code 已过期")
	}
	// 原子占用，防止并发把同一 code 兑换两次
	occupy := database.DB.Model(&models.LoginCode{}).Where("id = ? AND used = ?", record.ID, false).Update("used", true)
	if occupy.Error != nil {
		return nil, errors.New("code 状态更新失败")
	}
	if occupy.RowsAffected == 0 {
		return nil, errors.New("code 已使用")
	}
	return &record, nil
}

// QueryUserBySocialUID 通过第三方 UID 查询最近一次成功登录的用户信息
func QueryUserBySocialUID(appID, typeName, socialUID string) (*models.LoginRecord, error) {
	if socialUID == "" {
		return nil, errors.New("缺少 social_uid")
	}
	var app models.App
	if err := database.DB.Where("app_id = ?", appID).First(&app).Error; err != nil {
		return nil, errors.New("应用不存在")
	}

	q := database.DB.Where("app_id = ? AND (open_id = ? OR union_id = ?)", app.ID, socialUID, socialUID)
	// union_id 匹配保证跨 AppID 稳定（QQ unionid），open_id 匹配兼容存量接入方传 openid 查询
	// 彩虹协议 act=query 携带 type（登录类型），按其精确过滤，避免不同渠道 openid 撞库串号。
	// 登录记录的 platform 列历史上存过彩虹类型名（wx）与 provider 名（wechat）两种值，
	// 这里同时匹配两者以兼容存量数据。
	if typeName != "" {
		q = q.Where("platform IN ?", platformAliases(typeName, app.Mode))
	}
	var record models.LoginRecord
	if err := q.Order("id desc").First(&record).Error; err != nil {
		return nil, errors.New("未查询到用户登录记录")
	}
	return &record, nil
}

// platformAliases 返回某个登录类型在登录记录里可能出现的 platform 取值：
// 传入值本身、它对应的 provider 名（wx -> wechat）、以及它的彩虹类型名（wechat -> wx）。
func platformAliases(typeName, mode string) []string {
	aliases := []string{typeName}
	if providerName, ok := ResolveType(typeName, mode); ok && providerName != typeName {
		aliases = append(aliases, providerName)
	}
	if rainbowType := RainbowTypeName(typeName); rainbowType != typeName {
		aliases = append(aliases, rainbowType)
	}
	return aliases
}

func extraString(m map[string]interface{}, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}
