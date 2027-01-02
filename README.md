# OauthGo

[![Release CI](https://img.shields.io/github/actions/workflow/status/xiaoman1221/OauthGo/release.yml?label=Release&logo=github)](https://github.com/xiaoman1221/OauthGo/actions/workflows/release.yml)
[![Latest Release](https://img.shields.io/github/v/tag/xiaoman1221/OauthGo?label=Release&color=blue)](https://github.com/xiaoman1221/OauthGo/releases)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

使用 Go 编写的第三方登录聚合平台（兼容彩虹聚合登录），同时可作为标准 **OAuth2 / OIDC 授权服务器**与 **IDP / CAS**，为下游站点提供统一登录与单点授权。

## 功能特性

- **接入协议** - 彩虹兼容 / REST 签名 / OAuth2-OIDC（PKCE + Discovery）/ CAS 服务端
- **多端 SDK** - KMP 共享核心，一套代码三端通用
- **登录渠道** - 20 个第三方渠道 + 通用 OAuth2/OIDC 外部身份源
- **企业身份源** - LDAP 账密直验（无感回退）、CAS 统一认证跳转
- **SAML 2.0** - 双端：作为 IdP 对外 SSO + SLO（SP 注册管理）+ 作为 SP 接入外部 IdP
- **IDP / CAS** - 平台账号密码或 Passkey 直接授权
- **CAS 服务端** - 对外提供 CAS 1.0/2.0/3.0 校验 + Single Sign-Out
- **LDAP 服务端** - 对外提供标准 LDAP bind + search 目录服务
- **Passkey** - 无密码登录与通行密钥管理
- **应用管理** - 四种接入模式、回调白名单、多平台支持、普通用户创建开关与应用审核
- **用户系统** - 注册登录、改密找回、第三方绑定
- **登录记录** - 分页查询、CSV 导出
- **系统设置** - SMTP / SMS 验证码、SOCKS5 代理
- **安全中心** - 操作审计、IP/用户封禁、一键吊销凭证
- **登录兜底** - 未指定 type 返回方式选择页，账号密码始终可用
- **多账户切换** - 一个浏览器切换多个已登录账户（主站菜单 + 授权页）(#1 by [@menggangaaa](https://github.com/menggangaaa))

## 技术栈

**后端**：Go 1.27.5 + Gin、GORM + SQLite（单文件零依赖部署）、go-webauthn、JWT（控制台 HS256 / OIDC id_token RS256）

**前端**：React 18 + TypeScript + Vite、Shadcn UI + Tailwind CSS、Zustand、React Router

## 快速开始

### Docker 部署（推荐）

```bash
docker compose up -d   # 使用官方镜像 xiaoman1221/oauthgo:latest
```

访问 http://localhost:8080，数据持久化在宿主 `./data` 目录（挂载到容器 `/app/data`）。

建议部署前设置 `HOST`（站点对外地址，决定第三方回调与 OIDC issuer）与 `JWT_KEY`
（控制台登录密钥；**留空时首次启动自动生成随机密钥并持久化到数据库**，跨实例共享登录态才需显式配置）：

```bash
JWT_KEY=your-strong-random-secret HOST=https://oauth.example.com docker compose up -d
```

本地构建镜像（可选）：

```bash
docker build -t xiaoman1221/oauthgo:latest .
docker compose up -d
```

> CI 发布使用 `Dockerfile.release`：在 runner 上原生交叉编译出 linux/amd64、linux/arm64
> 二进制后只做 COPY 打包，避免 buildx 在 QEMU 模拟的 arm64 容器里跑 npm ci + go build
> 而触发 6 小时 job 上限。本地从源码完整构建仍使用根目录 `Dockerfile`。

<details>
<summary>中国大陆网络环境构建</summary>

Dockerfile 默认使用大陆可直连源（`goproxy.cn`、`npmmirror`），无需额外配置。海外构建切回官方源：

```bash
docker build \
  --build-arg GOPROXY=https://proxy.golang.org,direct \
  --build-arg GOSUMDB=sum.golang.org \
  --build-arg NPM_REGISTRY=https://registry.npmjs.org \
  -t xiaoman1221/oauthgo:latest .
```

无法拉取 Docker Hub 基础镜像时，用 `--build-arg BASE_NODE_IMAGE=...` / `BASE_GO_IMAGE=...` / `BASE_RUNTIME_IMAGE=...` 覆盖为阿里云镜像仓库地址。

</details>

### 手动部署

环境要求：Go 1.27.5+、Node.js 22+、npm。

```bash
cp .env.example .env   # 按需修改配置
make                   # 一键构建前端 + 后端（等价于 bash build.sh），产物 bin/oauthgo
./bin/oauthgo
```

| 变量 | 说明 | 默认值 |
|------|------|--------|
| `PORT` | 服务端口 | `8080` |
| `HOST` | 站点对外地址（第三方回调、OIDC issuer、Passkey RP 均由它派生） | `http://localhost:8080` |
| `JWT_KEY` | 控制台 JWT 密钥；**留空则首次启动自动生成随机密钥并持久化到数据库**，跨实例共享登录态时需显式配置 | 自动生成 |
| `GIN_MODE` | Gin 模式（debug / release） | `debug` |
| `DB_PATH` | SQLite 数据库文件路径 | `data.db` |
| `TRUSTED_PROXIES` | 可信代理 CIDR（逗号分隔）；反向代理部署时配置，默认不信任任何代理（防伪造 IP） | 空 |

> **反向代理与登录 IP 记录**：Nginx / Caddy / 宝塔等反代部署时，请务必配置 `TRUSTED_PROXIES`（如 `127.0.0.1` 或内网网段）。配置后 Gin 会识别 `X-Forwarded-For` / `X-Real-IP` 头，登录记录记录真实客户端 IP；未配置时所有登录 IP 都会是代理地址（如 `127.0.0.1`），且伪造该头无法冒充他人 IP。

### 默认账号

首次运行自动创建管理员账号 `admin`，**密码随机生成并只在首次启动的日志里打印一次**：

```text
已创建默认管理员账号: admin / <随机密码>（密码仅本次启动打印，请登录后立即修改）
```

请从启动日志中取出密码登录，并立即修改。早期版本使用公开的 `admin` / `123456`，公网部署会被直接接管。

## API 概览

| 模块 | 路径 | 说明 |
|------|------|------|
| 彩虹协议 | `/connect.php`（`/api/connect.php` 别名） | `act=login/callback/query`，GET/POST，兼容彩虹官方客户端（仅 Web 平台应用） |
| REST 接口 | `/api/v1/oauth` | `login` / `userinfo` / `query`，MD5 签名鉴权 |
| OAuth2/OIDC | `/authorize` `/token` `/userinfo` `/jwks` `/revoke` `/introspect` `/.well-known/openid-configuration` | 标准授权服务器，`/api/oauth2/*` 为等价别名 |
| CAS 服务端 | `/cas/login` `/cas/logout` `/cas/validate` `/cas/serviceValidate` `/cas/p3/serviceValidate` | 对外 CAS 协议（service 白名单在应用管理配置；logout 含 Single Sign-Out） |
| SAML IdP | `/saml/metadata` `/saml/sso` `/saml/slo` | 对外 SAML 2.0 SSO 与 SLO（SP 登记含 SLO 地址即可参与单点登出） |
| LDAP 服务端 | `ldap://HOST:1389`（端口可配） | 标准 LDAP bind + search（系统设置或应用管理「认证服务端」页配置） |
| 设备码授权 | `/device/authorize` `/device`（审批页）+ `POST /token`（`grant_type=urn:ietf:params:oauth:grant-type:device_code`） | RFC 8628，PC 端推荐；REST 风格端点 `/api/v1/device/*` 与之共用同一套状态机 |
| 第三方登录 | `/api/oauth` | 渠道发起/回调、主站登录、公开渠道列表 |
| 认证 | `/api/auth` | 注册、登录、验证码、找回密码、用户中心、第三方绑定、一次性登录码兑换 |
| Passkey | `/api/auth/passkey` | WebAuthn 注册 / 登录 / 管理 |
| 应用管理 | `/api/apps` | 应用 CRUD（需登录）；管理员审核 `POST /api/apps/:id/review`（普通用户创建的应用需审核通过后生效，可在系统设置开关） |
| 登录记录 | `/api/logins` | 查询 / 删除 / 批量删除 / CSV 导出（需登录） |
| 用户管理 | `/api/users` | 仅管理员 |
| 渠道配置 | `/api/providers` | 渠道凭据配置与测试，仅管理员 |
| 系统设置 | `/api/settings` | 读取（需登录）/ 写入（仅管理员） |
| 安全审计 | `/api/audit-logs` | 操作日志与安全事件查询（仅管理员，支持动作/结果/用户/关键字/日期过滤） |
| 安全中心 | `/api/security` | 封禁管理（IP / 用户）与重点监控账号（仅管理员） |
| 接口文档 | `/docs` | 接入文档、`openapi.yaml`、Swagger UI（`/docs/swagger`） |

## 多端接入（Web / iOS / Android / HarmonyOS / PC）

应用按 `platform` 区分目标平台，平台决定可用的回跳方式：

| 平台 | 回跳方式 | 协议 |
|------|---------|------|
| Web | http(s) 回调（域名白名单 / OAuth2 redirect_uris） | 彩虹协议 / REST / OAuth2-OIDC |
| iOS / Android / HarmonyOS | 自定义 scheme 回跳（应用登记 scheme，服务端 302 到 `scheme://oauth/callback?...` 唤起 App） | REST / OAuth2-OIDC（scheme 回跳强制 PKCE） |
| PC | 设备码（浏览器输 `user_code` 或点 `verification_uri_complete`）为主；登记 scheme 后也支持 scheme 唤起 | OAuth2-OIDC（设备码 grant）/ REST |

多端 SDK 采用 **Kotlin Multiplatform 共享核心** 架构：协议编排（签名 / PKCE / JSON / 设备码状态机）全部在共享核心 `com.manjiuqi.oauthgo:core`（v1.8.2 起发布至 Maven 仓库 https://m2.1v.fit/releases，`core` / `core-android` / `core-iosarm64` 等 artifact），iOS（Swift Package）、Android（Gradle 库）、HarmonyOS（HAR）为各平台薄壳层（浏览器会话 / HTTP 传输 / 安全随机数 / 线程模型）。应用管理页提供「多端接入 SDK」下载卡片；接入文档见「服务文档 → SDK 接入」。移动端推荐 OAuth2 + PKCE 公共客户端（免密、无内嵌 AppKey）；REST 签名模式作为兼容路径。

## 目标站点接入

### 彩虹协议（兼容）

1. 平台创建应用，获取 `appid` / `appkey`，配置支持的登录类型与回调域名白名单
2. 跳转登录（GET/POST 均可，参数可放查询串或表单）：

```text
GET /connect.php?act=login&appid={appid}&appkey={appkey}&type=gitee&redirect_uri={redirect_uri}
```

返回 `{code:0, msg:"succ", url, ...}`，引导用户访问 `url` 完成授权。

3. 授权后平台回跳 `redirect_uri?type={type}&code={code}&sign={sign}`（`sign` 覆盖 `type`+`code`，可服务端二次校验），用 `code` 换取用户信息：

```text
GET /connect.php?act=callback&appid={appid}&appkey={appkey}&type=gitee&code={code}
```

返回 `{code:0, social_uid, access_token, nickname, faceimg, gender, location, ip}`。`code` 一次性有效；也可用 `act=query&social_uid={social_uid}` 随时查询最近登录。

### REST 接口签名规则

除 `sign` 外的参数按 key 升序拼接为 `k1=v1&k2=v2...`，末尾追加 `&key={appkey}`，整体取 MD5 作为 `sign`。`userinfo` / `query` 仅凭签名鉴权，`login` 需携带 `appid` + `appkey`。

### OAuth2 / OIDC（授权服务器）

`appid` 即 `client_id`、`appkey` 即 `client_secret`；应用模式需为 `oauth2` / `compat`，并配置「OAuth2/OIDC 回调地址」白名单。任意 OIDC/OAuth2 客户端（oidc-client、Keycloak 等）可按 Discovery 自动接入：

```text
授权   GET  {HOST}/authorize?response_type=code&client_id={appid}&redirect_uri=...&scope=openid%20profile&state=...
回调   {redirect_uri}?code=...&state=...
令牌   POST {HOST}/token    (grant_type=authorization_code / refresh_token)
用户   GET  {HOST}/userinfo (Authorization: Bearer <access_token>)
发现   GET  {HOST}/.well-known/openid-configuration
公钥   GET  {HOST}/jwks     (id_token RS256 验签, kid=oauthgo-rsa-1)
```

- 回调白名单按 `scheme://host/path` 匹配、忽略 query，可接入在回跳地址上追加动态参数（如 `oauth_state`）的 SSO 平台；`client_id` / `redirect_uri` 兼容 `appid`、`redirect_url` 等非标准命名，POST `/authorize` 表单体同样有效
- 支持 PKCE（S256/plain）、refresh_token 轮换、nonce 透传写入 id_token、一次性授权码
- scope 含 `openid` 时签发 RS256 id_token；`profile` / `email` / `phone` scope 控制用户信息字段
- `/authorize` 未指定 `type` 时返回授权页：可选择第三方渠道，也可使用平台账号（密码或 Passkey）登录后直接授权
- 应用管理可配置「接入示例参数」（`key=value` 形式，如接入方自带的 `state` / `app_id` / `oauth_state`），仅用于生成应用接入文档里的示例地址，不参与任何校验；不配置则用默认示例值

### 安全与审计

- **操作审计**：所有写操作（应用、用户、设置、渠道、绑定、Passkey、登录/改密/找回、OAuth2 授权与令牌、彩虹/REST 协议）都会落库，包含操作人、时间、IP、访问方式、状态码与失败原因；成功后 401/403/429 同样记录。
- **请求参数**：保存脱敏副本（密码、令牌、密钥、验证码等按键名打码为 `***`，超长截断），便于回溯且不泄露凭据。
- **越权自动重点监控**：账号触发 403（权限不足）时自动标记为「重点监控」，管理员可在安全中心查看并取消。
- **封禁**：支持按客户端 IP（未认证也可拦截）与按用户封禁；用户封禁会立即吊销其全部会话与已签发 JWT。封禁拦截本身也会记入安全事件。
- **一键吊销凭证**：用户中心「在线会话」提供一键吊销，删除全部会话并把 `token_version` 自增，所有旧令牌立即失效。
- **保留期**：审计日志按设置项 `audit_log_retention_days`（默认 90 天）自动清理。

### 第三方登录失败怎么排查

1. **先确认 `HOST`**：回调地址由 `HOST` 拼成（`{HOST}/api/oauth/{渠道}/callback`），OIDC issuer 也取自它。未配置时启动日志会打印 `[WARN] 未配置 HOST`，此时回跳会指向 localhost。
2. **看安全中心的审计日志**：筛选动作 `auth.oauth.callback`，失败记录包含渠道名与具体原因（换取 token 失败、open_id 为空、用户被封禁等）。
3. **用户取消授权**：渠道回跳会带 `error=access_denied`，系统会回到登录页并提示，不再停留在回调地址。
4. **渠道配置**：企业微信仅支持企业自建应用（CorpApp）；飞书需在开发者后台配置重定向 URL 并开通通讯录相关权限（否则拿不到 open_id）。
5. **CDN 回源 301/302 跟随**：如果站前有阿里云 CDN / DCDN / ESA 等并开启了「回源 301/302 跟随」，
   节点会代替浏览器消费我们返回的 302（跳转渠道授权页），表现为地址栏一直停在
   `/api/oauth/{渠道}/login`、页面却是渠道的登录页。请在 CDN 侧关闭该功能（或仅对静态资源开启）。
   验证：`curl -sS -D - -o /dev/null https://你的域名/api/oauth/qq/login` 应返回 `HTTP/1.1 302`
   且 `Location: https://graph.qq.com/...`。

### 通用 OAuth2/OIDC 登录渠道（作为客户端）

在「登录渠道」中启用 `oauth2` 渠道，填入外部身份源的 Discovery URL（或手动端点）+ Client ID/Secret + scope，即可使用外部 OIDC 身份源登录，并可作为登录类型透传给目标站点。

## 项目结构

```
OauthGo/
├── main.go
├── config/        # 环境变量配置
├── router/        # 路由定义
├── handlers/      # 请求处理器（含测试）
├── services/      # 业务逻辑
├── providers/     # 第三方登录渠道适配器（20 个）
├── models/        # 数据模型
├── middleware/    # JWT 认证等中间件
├── database/      # 数据库初始化与迁移
├── utils/         # 工具函数
├── docs/          # 内嵌接口文档（openapi.yaml / Swagger UI）
└── web/           # React 前端（Vite，构建产物 dist/ 由后端托管）
```

## 升级注意

从旧版本升级时请留意以下行为变化：

1. **默认管理员密码随机**：首次启动生成的 `admin` 密码只在日志里打印一次（见上文「默认账号」）。已有实例不受影响。
2. **回调域名白名单不再默认放行**：彩虹协议 / REST 登录要求应用至少配置一个回调域名，空白名单的回跳请求会被拒绝（避免开放重定向与授权码外泄）。升级后请检查存量应用是否已配置白名单。
3. **渠道 `client_secret` 不再明文回传**：`GET /api/providers` 返回 `********` 占位符与 `client_secret_set` 标记。对接方如需读取真实密钥，请到数据库或直接在界面重新填写。
4. **新增限流**：登录、注册、验证码发送、找回密码与验证码校验均有限流；被限流时返回 HTTP 429。限流状态保存在进程内存中，重启即清零。

## License

[MIT](LICENSE) © 小满1221 (im@manjiuqi.com)
