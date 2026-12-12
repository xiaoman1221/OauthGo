package providers

import (
	"fmt"
	"net/url"
)

// WeComProvider 企业微信登录（企业自建应用 CorpApp）。
//
// 扩展配置:
//   - agent_id:  企业自建应用的 AgentId
//   - corp_id:   企业 ID（留空则用 ClientID）
//
// 说明：第三方应用（ServiceApp）的登录需要 suite_access_token，而 suite_access_token
// 依赖企业微信每 10 分钟推送一次的 suite_ticket，当前架构没有接收通道，无法可靠实现，
// 因此不再对外暴露该选项（选它会「授权成功但登录必然失败」）。
type WeComProvider struct {
	cfg Config
}

func (p *WeComProvider) Name() string { return "wecom" }

func (p *WeComProvider) GetAuthURL(state string) string {
	redirect := url.QueryEscape(p.cfg.RedirectURL)
	return fmt.Sprintf(
		"https://login.work.weixin.qq.com/wwlogin/sso/login?login_type=CorpApp&appid=%s&agentid=%s&redirect_uri=%s&state=%s",
		p.cfg.ClientID, url.QueryEscape(p.cfg.ExtraString("agent_id")), redirect, url.QueryEscape(state))
}

func (p *WeComProvider) GetUserInfo(code string) (*UserInfo, error) {
	corpID := p.cfg.ClientID
	if v := p.cfg.ExtraString("corp_id"); v != "" {
		corpID = v
	}

	var token struct {
		Errcode     int    `json:"errcode"`
		Errmsg      string `json:"errmsg"`
		AccessToken string `json:"access_token"`
	}
	tokenURL := fmt.Sprintf("https://qyapi.weixin.qq.com/cgi-bin/gettoken?corpid=%s&corpsecret=%s",
		corpID, p.cfg.ClientSecret)
	if err := getJSON(tokenURL, &token); err != nil {
		return nil, err
	}
	if token.AccessToken == "" {
		return nil, fmt.Errorf("企业微信获取 access_token 失败: %d %s", token.Errcode, token.Errmsg)
	}

	var userInfo struct {
		Errcode  int    `json:"errcode"`
		Errmsg   string `json:"errmsg"`
		UserID   string `json:"UserId"`
		OpenID   string `json:"OpenId"`
		DeviceID string `json:"DeviceId"`
	}
	userInfoURL := fmt.Sprintf("https://qyapi.weixin.qq.com/cgi-bin/user/getuserinfo?access_token=%s&code=%s",
		url.QueryEscape(token.AccessToken), url.QueryEscape(code))
	if err := getJSON(userInfoURL, &userInfo); err != nil {
		return nil, err
	}
	if userInfo.UserID == "" && userInfo.OpenID == "" {
		return nil, fmt.Errorf("企业微信获取用户信息失败: %d %s", userInfo.Errcode, userInfo.Errmsg)
	}

	info := &UserInfo{OpenID: userInfo.UserID}
	if userInfo.UserID == "" {
		info.OpenID = userInfo.OpenID
		return info, nil
	}

	// 通过 UserId 获取成员详情
	var user struct {
		Errcode int    `json:"errcode"`
		Errmsg  string `json:"errmsg"`
		Name    string `json:"name"`
		Avatar  string `json:"avatar"`
		Email   string `json:"email"`
	}
	userURL := fmt.Sprintf("https://qyapi.weixin.qq.com/cgi-bin/user/get?access_token=%s&userid=%s",
		url.QueryEscape(token.AccessToken), url.QueryEscape(userInfo.UserID))
	if err := getJSON(userURL, &user); err == nil && user.Errcode == 0 {
		info.Nickname = user.Name
		info.Avatar = user.Avatar
		info.Email = user.Email
	}
	return info, nil
}
