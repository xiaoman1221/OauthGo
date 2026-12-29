package providers

import (
	"encoding/json"
	"fmt"
	"net/url"
)

// QQProvider QQ 登录
type QQProvider struct {
	cfg Config
}

func (p *QQProvider) Name() string { return "qq" }

func (p *QQProvider) GetAuthURL(state string) string {
	return fmt.Sprintf(
		"https://graph.qq.com/oauth2.0/authorize?response_type=code&client_id=%s&redirect_uri=%s&state=%s&scope=get_user_info",
		p.cfg.ClientID, url.QueryEscape(p.cfg.RedirectURL), url.QueryEscape(state))
}

func (p *QQProvider) GetUserInfo(code string) (*UserInfo, error) {
	tokenURL := fmt.Sprintf(
		"https://graph.qq.com/oauth2.0/token?grant_type=authorization_code&client_id=%s&client_secret=%s&code=%s&redirect_uri=%s",
		p.cfg.ClientID, p.cfg.ClientSecret, url.QueryEscape(code), url.QueryEscape(p.cfg.RedirectURL))

	raw, err := getText(tokenURL)
	if err != nil {
		return nil, err
	}
	params := parseQueryString(raw)
	accessToken := params.Get("access_token")
	if accessToken == "" {
		return nil, fmt.Errorf("QQ 获取 access_token 失败: %s", raw)
	}

	// 获取 openid / unionid（getUnionId：同一开发者主体下 unionid 不随 AppID 变化）
	// unionid=1 显式要求返回 unionid（QQ 互联 getUnionId 接口约定）
	meURL := fmt.Sprintf("https://graph.qq.com/oauth2.0/me?access_token=%s&unionid=1", url.QueryEscape(accessToken))
	meRaw, err := getText(meURL)
	if err != nil {
		return nil, err
	}
	meJSON, err := extractJSONCallback(meRaw)
	if err != nil {
		return nil, err
	}
	var me struct {
		ClientID string `json:"client_id"`
		OpenID   string `json:"openid"`
		UnionID  string `json:"unionid"`
	}
	if err := json.Unmarshal([]byte(meJSON), &me); err != nil {
		return nil, err
	}
	// 账号唯一标识必须使用 unionid：openid 在更换 AppID 后会变化，导致同一用户被识别为新用户。
	// QQ 互联应用需具备 unionid 权限（2019-04 之后新建应用默认具备，老应用需在互联平台申请）。
	if me.UnionID == "" {
		return nil, fmt.Errorf("QQ 未返回 unionid，请在 QQ 互联平台为应用开通 unionid 权限（老应用需重新申请），否则无法保证账号标识跨应用稳定")
	}

	userURL := fmt.Sprintf(
		"https://graph.qq.com/user/get_user_info?access_token=%s&oauth_consumer_key=%s&openid=%s",
		url.QueryEscape(accessToken), p.cfg.ClientID, url.QueryEscape(me.OpenID))

	var userResp struct {
		Ret          int    `json:"ret"`
		Msg          string `json:"msg"`
		Nickname     string `json:"nickname"`
		FigureURLQQ1 string `json:"figureurl_qq_1"`
		FigureURLQQ2 string `json:"figureurl_qq_2"`
	}
	if err := getJSON(userURL, &userResp); err != nil {
		return nil, err
	}
	if userResp.Ret != 0 {
		return nil, fmt.Errorf("QQ 获取用户信息失败: %s", userResp.Msg)
	}

	avatar := userResp.FigureURLQQ2
	if avatar == "" {
		avatar = userResp.FigureURLQQ1
	}
	return &UserInfo{
		OpenID:      me.OpenID,
		UnionID:     me.UnionID,
		Nickname:    userResp.Nickname,
		Avatar:      avatar,
		AccessToken: accessToken,
	}, nil
}
