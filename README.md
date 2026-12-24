# LumeIDC 半成品

免费开源的 IDC 财务管理系统（Go + PostgreSQL）。

## 特性

- 单二进制部署，模板与迁移全部内嵌
- 安装向导：浏览器打开即装，装完自动锁定
- 用户端：注册/登录、产品购买、账单支付、我的服务、自动续期
- 服务生命周期：到期停机 → 30 天宽限后删除
- 支付：模拟网关（测试用）、易支付协议、支付宝（当面付扫码 / 电脑网站支付 / 手机网站支付）、微信支付（Native 扫码 / H5），后台可配置
- 安全：bcrypt 密码、参数化查询全覆盖、CSRF 校验、HMAC 签名会话、登录延迟限速

## 环境要求

- Go 1.26.12+（仅编译时需要，与 `go.mod` 保持一致）
- PostgreSQL 12+

## 快速开始

1. 编译：

```
go build -o lumeidc ./cmd/lumeidc
```

2. 运行（需先建好 PostgreSQL 数据库）：

```
./lumeidc
```

3. 浏览器打开 `http://localhost:8080/install`，按表单填写数据库地址/端口/库名/用户/密码和管理员账号，提交即完成安装。

安装完成后 `config.yaml` 自动生成（权限 0600），安装向导永久锁定。修改监听端口可直接改配置文件或用环境变量 `LISTEN=:9000` 覆盖。

## 升级说明

启动时会自动执行内嵌迁移。若数据库还有更早的未执行迁移（例如只迁移到 079），请先由有权限的数据库账号执行完所有未完成迁移（含 080 的 `ALTER TABLE` 和 081–086 的索引迁移），不能只预建索引。

081–086 使用 `CREATE INDEX CONCURRENTLY`，需要数据库账号对目标业务表有创建索引权限，并需要写入 `schema_migrations` 登记版本。若复用仅有运行权限的既有账号，且更早迁移均已登记，可由有权限的账号预建以下索引（定义一致且有效时迁移会跳过创建，但仍需启动账号能写入 `schema_migrations`；否则请由有权限的账号先完成迁移）：

- `idx_invoices_order` on `invoices(order_id)`
- `idx_services_order` on `services(order_id)`
- `idx_fulfillment_jobs_service` on `fulfillment_jobs(service_id, status)`
- `idx_orders_service` on `orders(service_id) WHERE service_id IS NOT NULL`
- `idx_coupon_usages_order` on `coupon_usages(order_id)`
- `idx_notifications_user_id` on `notifications(user_id, id DESC)`

并发建索引中断留下的无效索引会在下次启动时自动删除并重建；若同名索引定义与迁移不一致，启动会报错并提示人工核对。

## 支付配置

登录管理后台 `/admin` → 支付网关，新增“支付宝”实例，填写应用 ID、应用私钥和支付宝公钥。应用公钥需先上传到支付宝开放平台；支付宝公钥用于服务器验证异步回调，两者不是同一把公钥。在线支付手续费率可在每个网关实例中单独设置（0 到 100%，按分四舍五入）；支付页会按所选网关的费率向用户加收，余额支付不收手续费。在线充值的手续费由用户承担，但充值到账仍为充值本金。

每个实例的“支付模式”决定付款形态：
- **扫码模式**（支付宝默认）：电脑端显示本站二维码结算页（支付宝走当面付预下单）。手机端会自动改走「手机网站支付」跳转，避免用户在自己手机上看到无法扫描的二维码；未签约「手机网站支付」时可开启「手机端也扫码」回退为二维码。易支付该模式调用上游 API 取二维码。
- **跳转模式**（易支付默认）：直接打开上游收银台。支付宝按浏览器 UA 选择电脑网站支付 / 手机网站支付；易支付提交到上游托管收银台。

支付宝的跳转模式与手机端跳转都需在开放平台签约对应产品（电脑网站支付 / 手机网站支付），否则收银台会报 ISV 权限不足。

异步回调地址为 `{base_url}/pay/notify?code=网关编码`，请确保支付宝平台能访问。支付宝应用需配置 RSA2，并将回调地址配置为该地址。

### 微信支付

新增“微信支付”实例，需填写 7 项凭据：微信 AppID、商户号、商户 API 私钥、APIv3 密钥（32 位）、商户证书序列号、微信支付公钥及其公钥 ID。微信自 2024-10 起不再为新商户提供平台证书下载，因此本项目只支持**公钥模式**验签。

微信支付没有“电脑端网页跳转收银台”形态，也**没有支付模式开关**，按设备自动选择：电脑端走 Native 扫码（本站二维码结算页），手机端走 H5 支付跳转。微信内置浏览器两者都不可用（需 JSAPI + 公众号授权，尚未实现），此时会提示用户改用浏览器打开。

回调地址为 `{base_url}/pay/网关编码/notify`——微信明确禁止 `notify_url` 携带查询参数，故改用路径段承载网关编码。该地址必须为公网可访问的 **HTTPS**。应答体为 `{"code":"SUCCESS","message":"成功"}`，否则微信会持续重试。

## 测试

单元测试无需数据库；数据库集成测试需设置环境变量：

```
TEST_DATABASE_DSN="postgres://user:pass@host:5432/db?sslmode=disable" go test ./...
```

## 目录结构

```
cmd/lumeidc/          入口
internal/config       配置加载
internal/db           连接与迁移
internal/middleware   会话 / CSRF / 权限
internal/handler      HTTP 处理器、SPA 外壳与 JSON API
internal/repo         数据访问（全参数化）
internal/service      业务逻辑（订单/支付/服务）
internal/gateway      支付网关接口与实现
internal/cron         定时任务（到期停机/删除）
internal/db/migrations  SQL 迁移文件
web/                  Vue3 + TS + Element Plus + Tailwind 前端工程（Vite 双入口）
```

## UI 架构（前后端分离）

前端为 **Vue3 SPA**（`web/`，Vite 构建，产物 `go:embed` 进单二进制）。**SPA 为前台与后台的唯一界面**，Go 侧对同一 URL 提供 JSON API；仅少量无状态/流程页保留 SSR。前端构建产物是**强制依赖**：`internal/handler/webui/dist` 缺失时进程拒绝启动并提示 `cd web && npm run build`。

**内容协商**：后端在**同一 URL**上按客户端返回 SPA 外壳（HTML）或 JSON——浏览器导航（`Accept` 含 `text/html`）由 `handler.SPAGate` 返回 SPA 外壳；SPA 的 `fetch` 显式携带 `Accept: application/json` 走 JSON API（见 `internal/handler/json.go` 的 `wantsJSON`）。会话（HMAC cookie）与 CSRF（`X-CSRF-Token` 请求头 / `_csrf` 表单字段）两种形态共用同一套会话存储，前台启动先调 `GET /session` 获取 csrf / 站点 / 登录态。

**SPA 接管范围（`handler.SPAGate` 的 `spaOwned`）**：

```
/            /cart          /buy/{id}      /pay/{id}
/services    /services/{id} /user          /user/{recharge,invoices,password,profile}
/notifications
```

这些路径的旧 SSR 模板与渲染分支**已删除**；`/login`、`/register`、`/user/verification` 通常也由 SPA 接管。

**仍由 SSR 承载（不可删）**：
- `/install`（安装向导，装完锁定）。
- `/services/{id}` 的**子路径**：JSON 端点 `blocks` / `block/{fn}` / `block-rules` / `snapshot` / `chart` / `usage` / `power` / `traffic` 等，以及 `vnc-ws`（wss 隧道）与 `vnc-pass`（当前 VNC 会话密码）。
- `/pay/notify`（网关回调）、`/pay/qr`（本站二维码结算页）、`/mock/pay/{no}`（测试网关页）。
- **认证页**：后台登录 `/admin/login`，以及部署启用**手机号流程**（`login_phone_otp_enabled` / `registration_phone_enabled`）时的 `/login`、`/register`（`auth.html`）。
- **实名插件流程**：配置了自动实名插件（`verification_provider` 非空且非 `manual`）时的 `/user/verification`（`site.html` + `user_verification.html`）。

前两个认证/实名判定见组合根 `authReady` / `verifyReady`。新增 SPA 页面时，若该 URL 同时存在 SSR 路由，需把它加进 `spaOwned` 并补 `TestSpaOwned` 断言。

**管理后台入口**：后台 SPA（`dist/admin.html`，hash 路由）由 `SPAGate` 挂在**后台根路径**上——默认 `/admin`，启用自定义后台路径后即该路径（`AdminPath` 中间件会把它改写为内部 `/admin`）。后台所有列表/表单/写操作均为 JSON API，旧后台模板与 `renderAdmin` 已删除；`/admin/login` 保留 SSR 图形验证码页。自定义路径启用时直连 `/admin` 仍返回 404（不泄漏路径）。

**构建**：

```
cd web && npm install && npm run build   # 产物 → internal/handler/webui/dist
cd .. && go build -o lumeidc ./cmd/lumeidc
```

`webui/dist` 已加入 `.gitignore`（仅保留 `.gitkeep` 占位），干净 clone 可直接 `go build`/`go test`；但**运行前必须构建前端**，否则进程启动时即报错。仅构建机需要 Node，运行环境仍为单二进制。

**已知取舍（体积）**：Element Plus 已通过 `unplugin-vue-components` + `unplugin-auto-import` + `unplugin-element-plus` 按需引入，中文由 `AdminRoot.vue` 的 `ElConfigProvider` 配置；ECharts 仅注册折线/柱状图所需模块并异步加载，不进首屏。如需进一步瘦身，可在 `npm run build` 后检查产物，按需拆分 vendor chunk（echarts / novnc / element-plus）。

开发期 `web/` 内 `npm run dev` 会把 API 代理到本地 Go 服务（`/__api/*` → `:8080`，即 `config.yaml` 的 `listen` 默认值；若本地改了端口，用 `LUME_DEV_API=http://localhost:端口 npm run dev` 覆盖）。

**供应商能力契约**：供应商差异全部改为结构化声明、由 SPA 渲染——后台产品表单用 `ProductFormSpecProvider`（`ProductFormField`），用户侧服务详情「功能面板」用 `ModuleBlocksProvider` / `ModuleProvider`（`/services/{id}/blocks`、`/block-rules`、`/snapshot` 等 JSON 端点，前端组件 `web/src/components/ServiceBlocks.vue` 渲染 NAT 转发 / 共享建站 / 安全组 / 实例设置 / 快照备份）。原「HTML+脚本插槽」机制（`productform.html`、`widget.html` 与依赖 Bootstrap4/jQuery 的模块页）已删除，不再由 Go 原生渲染。

VNC 控制台为前台 SPA 页面（`/services/{id}/console`，`web/src/views/ServiceConsole.vue`），满屏裸页（路由 `meta.bare`，不套前台头尾），noVNC 以 `@novnc/novnc` 随前端打包；Go 侧只保留 wss 隧道 `vnc-ws` 与会话密码 `vnc-pass`，上游 wss 地址与令牌不下发浏览器。

安装结果页（`done.html`、`error.html`）仍由 Go 原生渲染，样式已全部内联，不依赖外部静态资源。


## License

MIT
