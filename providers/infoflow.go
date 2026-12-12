package providers

import (
	"fmt"
	"net/url"
)

// InfoflowProvider 如流（百度企业 IM）登录。
// 不同版本的开放平台返回结构不完全一致（扁平 / data 包裹、id / open_id / userid 命名），
// 这里做兼容解析，避免因字段差异导致「授权成功但登录失败」。
type InfoflowProvider struct {
	cfg Config
}

func (p *InfoflowProvider) Name() string { return "infoflow" }

func (p *InfoflowProvider) GetAuthURL(state string) string {
	return fmt.Sprintf(
		"https://xpc.im.baidu.com/oauth2/authorize?appid=%s&redirect_uri=%s&state=%s",
		p.cfg.ClientID, url.QueryEscape(p.cfg.RedirectURL), url.QueryEscape(state))
}

func (p *InfoflowProvider) GetUserInfo(code string) (*UserInfo, error) {
	tokenURL := fmt.Sprintf(
		"https://xpc.im.baidu.com/oauth2/token?appid=%s&secret=%s&code=%s&grant_type=authorization_code",
		p.cfg.ClientID, p.cfg.ClientSecret, url.QueryEscape(code))

	var token struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		ErrMsg      string `json:"error_description"`
		ErrCode     int    `json:"errcode"`
		Message     string `json:"message"`
		Data        struct {
			AccessToken string `json:"access_token"`
		} `json:"data"`
	}
	if err := getJSON(tokenURL, &token); err != nil {
		return nil, err
	}
	accessToken := firstNonEmpty(token.AccessToken, token.Data.AccessToken)
	if accessToken == "" {
		return nil, fmt.Errorf("如流获取 access_token 失败: %d %s",
			token.ErrCode, firstNonEmpty(token.ErrMsg, token.Error, token.Message))
	}

	userURL := fmt.Sprintf("https://xpc.im.baidu.com/oauth2/userinfo?access_token=%s",
		url.QueryEscape(accessToken))

	type infoflowUser struct {
		ID        string `json:"id"`
		OpenID    string `json:"open_id"`
		UserID    string `json:"userid"`
		Name      string `json:"name"`
		Nickname  string `json:"nickname"`
		Avatar    string `json:"avatar"`
		AvatarURL string `json:"avatar_url"`
		Email     string `json:"email"`
	}
	var user struct {
		infoflowUser
		Data infoflowUser `json:"data"`
	}
	if err := getJSON(userURL, &user); err != nil {
		return nil, err
	}

	info := &UserInfo{
		OpenID:   firstNonEmpty(user.ID, user.OpenID, user.UserID, user.Data.ID, user.Data.OpenID, user.Data.UserID),
		Nickname: firstNonEmpty(user.Name, user.Nickname, user.Data.Name, user.Data.Nickname),
		Avatar:   firstNonEmpty(user.AvatarURL, user.Avatar, user.Data.AvatarURL, user.Data.Avatar),
		Email:    firstNonEmpty(user.Email, user.Data.Email),
	}
	if info.OpenID == "" {
		return nil, fmt.Errorf("如流未返回用户唯一标识，请检查应用权限或接口返回结构")
	}
	return info, nil
}
