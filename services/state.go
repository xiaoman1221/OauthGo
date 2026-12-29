package services

import (
	"time"

	"OauthGo/utils"
)

// StateKind 标识一个 state 属于哪条登录流程。
//
// 重构前同一个 state 参数要在 4 个互不相干的内存 map 里「挨个试」
// （AppSession / BindSession / OAuthCtx / 裸 state），加一条流程就得改分派链。
// 现在只有一个存储，Kind 决定回调怎么走。
type StateKind string

const (
	// StateKindApp 目标站点登录（彩虹 / REST 协议）
	StateKindApp StateKind = "app"
	// StateKindBind 用户中心绑定第三方账号
	StateKindBind StateKind = "bind"
	// StateKindOAuth 标准 OAuth2 / OIDC 授权流程
	StateKindOAuth StateKind = "oauth"
	// StateKindLogin 主站（控制台）第三方登录，无需额外载荷
	StateKindLogin StateKind = "login"
	// StateKindDevice 设备码审批页第三方登录：登录成功建立会话 Cookie 后回审批页继续确认
	StateKindDevice StateKind = "device"
)

const (
	// stateTTL 各类 state 的有效期（用户从发起跳走到回到回调必须完成的时间）
	stateTTL = 10 * time.Minute
	// stateStoreMaxSize 授权上下文容量上限，防止未认证请求把内存刷满
	stateStoreMaxSize = 1 << 16
)

// StateData 一次跨跳转的登录上下文。按 Kind 只使用对应字段。
type StateData struct {
	Kind   StateKind
	App    AppSession
	Bind   BindSession
	OAuth  OAuthCtx
	Device DeviceSession
}

// DeviceSession 设备码审批登录上下文：回调成功后回审批页继续确认该设备码。
type DeviceSession struct {
	UserCode string
}

var stateStore = NewExpiringStore[StateData](stateTTL, stateStoreMaxSize)

// putState 生成随机 state 并保存上下文，返回 state 值。
func putState(data StateData) string {
	id := utils.RandomString(32)
	stateStore.Set(id, data, stateTTL)
	return id
}

// TakeState 取出并消费 state（一次性）。调用方按 data.Kind 分派。
func TakeState(id string) (StateData, bool) {
	if id == "" {
		return StateData{}, false
	}
	return stateStore.Take(id)
}

// GetAppSession 非消费读取目标站点登录会话（选择页可反复刷新 / 重试）。
// 只有 Kind 为 App 的会话有效。
func GetAppSession(id string) (AppSession, bool) {
	if id == "" {
		return AppSession{}, false
	}
	data, ok := stateStore.Get(id)
	if !ok || data.Kind != StateKindApp {
		return AppSession{}, false
	}
	return data.App, true
}

// NewLoginState 为主站第三方登录生成 state（回调时无需额外上下文）。
func NewLoginState() string {
	return putState(StateData{Kind: StateKindLogin})
}

// CreateDeviceLoginState 为设备码审批页的第三方登录生成 state。
// 回调成功后建立会话并 302 回 /device?user_code=xxx 继续审批。
func CreateDeviceLoginState(userCode string) string {
	return putState(StateData{Kind: StateKindDevice, Device: DeviceSession{UserCode: userCode}})
}

// CreateAppSession 创建目标站点登录会话并返回 state。
func CreateAppSession(appID, providerName, typeName, redirectURI string) string {
	return putState(StateData{
		Kind: StateKindApp,
		App: AppSession{
			AppID:       appID,
			Provider:    providerName,
			Type:        typeName,
			RedirectURI: redirectURI,
		},
	})
}

// CreateBindSession 创建账号绑定会话并返回 state。
func CreateBindSession(userID uint, providerName string) string {
	return putState(StateData{
		Kind: StateKindBind,
		Bind: BindSession{UserID: userID, Provider: providerName},
	})
}

// CreateOAuthCtx 创建 OAuth2 授权上下文并返回其 ID（同时作为回调 state 与页面 ctx_id）。
func CreateOAuthCtx(ctx OAuthCtx) string {
	return putState(StateData{Kind: StateKindOAuth, OAuth: ctx})
}

// TakeOAuthCtx 按 ID 取出并消费授权上下文。
func TakeOAuthCtx(id string) (OAuthCtx, bool) {
	data, ok := TakeState(id)
	if !ok || data.Kind != StateKindOAuth {
		return OAuthCtx{}, false
	}
	return data.OAuth, true
}
