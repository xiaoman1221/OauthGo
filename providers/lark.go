package providers

import (
	"fmt"
	"net/url"
)

// LarkProvider 飞书登录（网页应用）。
//
// 当前官方推荐流程：
//   - 授权：https://accounts.feishu.cn/open-apis/authen/v1/authorize
//   - 换 token：POST https://open.feishu.cn/open-apis/authen/v2/oauth/token（响应为扁平结构）
//   - 用户信息：GET https://open.feishu.cn/open-apis/authen/v1/user_info（用户字段在 data 下）
//
// 旧实现用的是 /authen/v1/oidc/access_token，且把 token 与用户信息都按「扁平结构」解析，
// 实际两者分别是「data 包裹」与「v2 扁平」，导致 open_id 永远为空、登录必然失败。
type LarkProvider struct {
	cfg Config
}

func (p *LarkProvider) Name() string { return "lark" }

func (p *LarkProvider) GetAuthURL(state string) string {
	// 不传 scope：应用未申请对应权限点位时授权页会直接报错，导致根本无法登录
	return fmt.Sprintf(
		"https://accounts.feishu.cn/open-apis/authen/v1/authorize?client_id=%s&redirect_uri=%s&state=%s&response_type=code",
		url.QueryEscape(p.cfg.ClientID), url.QueryEscape(p.cfg.RedirectURL), url.QueryEscape(state))
}

func (p *LarkProvider) GetUserInfo(code string) (*UserInfo, error) {
	var tokenResp struct {
		Code        int    `json:"code"`
		Msg         string `json:"msg"`
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		// 兼容旧版 /authen/v1/oidc/access_token 的嵌套返回
		Data struct {
			AccessToken string `json:"access_token"`
		} `json:"data"`
	}
	if err := postJSON("https://open.feishu.cn/open-apis/authen/v2/oauth/token", map[string]string{
		"grant_type":    "authorization_code",
		"client_id":     p.cfg.ClientID,
		"client_secret": p.cfg.ClientSecret,
		"code":          code,
	}, &tokenResp); err != nil {
		return nil, err
	}

	accessToken := tokenResp.AccessToken
	if accessToken == "" {
		accessToken = tokenResp.Data.AccessToken
	}
	if accessToken == "" {
		return nil, fmt.Errorf("飞书获取 user_access_token 失败: %d %s", tokenResp.Code, tokenResp.Msg)
	}

	var userResp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			OpenID  string `json:"open_id"`
			UnionID string `json:"union_id"`
			UserID  string `json:"user_id"`
			Name    string `json:"name"`
			EnName  string `json:"en_name"`
			Avatar  string `json:"avatar_url"`
			Email   string `json:"email"`
		} `json:"data"`
		// 兼容扁平返回
		OpenID  string `json:"open_id"`
		UnionID string `json:"union_id"`
		Name    string `json:"name"`
		Avatar  string `json:"avatar_url"`
		Email   string `json:"email"`
	}
	if err := getJSONWithHeaders("https://open.feishu.cn/open-apis/authen/v1/user_info", map[string]string{
		"Authorization": "Bearer " + accessToken,
	}, &userResp); err != nil {
		return nil, err
	}
	if userResp.Code != 0 {
		return nil, fmt.Errorf("飞书获取用户信息失败: %d %s", userResp.Code, userResp.Msg)
	}

	info := &UserInfo{
		OpenID:      firstNonEmpty(userResp.Data.OpenID, userResp.OpenID),
		UnionID:     firstNonEmpty(userResp.Data.UnionID, userResp.UnionID),
		Nickname:    firstNonEmpty(userResp.Data.Name, userResp.Data.EnName, userResp.Name),
		Avatar:      firstNonEmpty(userResp.Data.Avatar, userResp.Avatar),
		Email:       firstNonEmpty(userResp.Data.Email, userResp.Email),
		AccessToken: accessToken,
	}
	if info.OpenID == "" && info.UnionID == "" {
		return nil, fmt.Errorf("飞书未返回 open_id / union_id，请确认应用已开通通讯录相关权限")
	}
	return info, nil
}
