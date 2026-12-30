# HTTP 路由与授权

在 `.env` 中用 `CATCHADMIN_ROUTE_PREFIX` 设置后台前缀，默认值为 `/admin`。资源 `entries` 的列表默认挂在 `GET /admin/entries`，设为 `/ops` 后挂在 `GET /ops/entries`，设为 `/` 则挂在 `GET /entries`。三个地址使用同一个路由名 `entries.index`。[注册入口](../register.go)

插件在 `plugin.Definition{Routes: routes.Admin}` 中传入路由注册函数。传入的 `*routing.Router` 已配置后台前缀、JSON 响应、请求语言、API 中间件和 `requireEnabled`。插件自行选择业务中间件。下面的代码放在业务插件的 `routes/admin.go`，`middleware` 来自 `plugins/admin/middleware`，`routing` 来自 `go.laravel.com/routing`。

```go
func Admin(router *routing.Router) {
    router.Get("/entries", handlers.Index).Name("entries.index")

    signedIn := router.Middleware(middleware.Authenticate{})
    signedIn.Get("/entries/mine", handlers.Mine).Name("entries.mine")

    signedIn.Middleware(middleware.Permission{}).Post("/entries", handlers.Store).Name("entries.store")
}
```

提供认证或授权中间件的插件在入口中登记契约。标准 Admin 已登记 `Authenticate` 和 `Permission`，使用标准 Admin 中间件的业务插件只需在 `Manifest.Requires` 或 `Manifest.Dependencies.Plugins` 声明 `admin`，不重复登记。

```go
Plugin: plugin.Definition{
    Routes: routes.Admin,
    MiddlewareContracts: []plugin.MiddlewareContract{
        {Middleware: middleware.Authenticate{}, Authentication: true},
        {Middleware: middleware.Permission{}, Authorization: true},
    },
}
```

此例允许访客查看列表，登录后可查看自己的记录，新增记录还需要 `entries.store` 权限。使用 Admin 中间件的其他插件须在 `Manifest.Requires` 或 `Manifest.Dependencies.Plugins` 显式声明 `admin` 及版本约束，在 `Manifest.Permissions` 声明 `entries.store`，按需在 `Manifest.Menus` 配置页面和按钮。[插件契约](02-plugins.md)

`plugin.NewCatalog` 用临时 Router 校验路由名、路径和冲突。路由名全局唯一，可用点号分段，每段以英文字母开头，后续可用英文字母、数字、下划线和连字符。若路由名与其他插件声明的权限键相同，须显式依赖该插件。应用挂载路由时再次调用回调，两次声明应一致且无外部副作用。数据库查询和业务写入放在请求处理阶段。[路由校验](../plugin/routes.go) · [应用路由](https://github.com/catch-admin/go/tree/main/routes)

新接口使用稳定的成功响应并[关联真实类型](12-openapi.md)。例如在 `/positions/{id}` 前注册 `GET /positions/options`，独立命名为 `permission.positions.options`。岗位选项沿用登录认证，复用岗位列表的动作权限、名称和状态筛选及排序，只返回 `id`、`name` 和 `status`。

复用列表权限时，让 `middleware.Permission{Action: actions[name]}` 和 `Definition.PermissionActions` 读取同一份映射。岗位的选项路由映射到 `permission.positions.index`，无需新增按钮。工具按中间件名称查找 `MiddlewareContracts`，识别认证和授权用途。用 `catch:inspect`、`catch:check` 和 OpenAPI 的 `x-catchadmin-permission` 核对声明，在来源 IP 通过白名单检查的前提下，分别以访客、无列表权限和仅有列表权限的用户发起请求，验证 401、403 和可访问。

在项目根目录运行 `go run . route:list --middleware`，可以查看已注册的 HTTP 方法、完整路径、路由名、Handler 和每个动作的中间件。

- **中间件** 后台路由沿用应用的 API 中间件栈。前端跨域访问后台时，在 Laravel 的 `HandleCORS.Paths` 中加入对应的后台路径，例如 `ops/*`，并配置允许的来源。[跨域配置](https://github.com/catch-admin/go/blob/main/bootstrap/app.go)
- **执行顺序** 请求语言 → 应用 API 中间件 → `requireEnabled` 检查插件及传递依赖的启用状态 → 插件路由中间件 → Laravel 解析请求体 → Handler。插件或依赖停用时返回 404。[注册](../register.go)
- **Admin 鉴权** 登录路由单独限流。资料和退出路由使用 `middleware.Authenticate{}`。管理路由在认证后执行 `middleware.Permission{}`，默认以 `r.Route().Name` 为权限键。`Authenticate` 先[检查来源 IP](https://github.com/catch-admin/go/blob/main/plugins/admin/middleware/login_throttle.go)，白名单拒绝时直接返回 403。通过 IP 检查后，未登录返回 401，已登录但权限不足返回 403，内部错误返回 500。[Admin 路由](https://github.com/catch-admin/go/blob/main/plugins/admin/routes/admin.go) · [认证](https://github.com/catch-admin/go/blob/main/plugins/admin/middleware/authenticate.go) · [授权](https://github.com/catch-admin/go/blob/main/plugins/admin/middleware/permission.go)
- **详情权限** 菜单、部门、角色的详情分别使用 `permission.menus.show`、`permission.departments.show`、`permission.roles.show`。列表的 `.index` 和详情的 `.show` 分别授权。缺少权限节点时，运行 `go run . permission:sync:menus` 补齐节点，再按需为角色授予详情权限。
- **数据权限** 认证中间件用 `access.WithSubject(ctx, subject)` 写入 `*access.Subject`，Handler 用 `access.Current(r)` 取主体。表资源用 `resource.ForSubject` 限定行范围，缺少主体时返回 401。`AllowField` 限制可见列。[模型列表](05-model-lists.md) · [表资源](06-table-resources.md)
- **响应** 插件 Handler 统一使用 [api 包](../api/response.go)。成功时用 `api.OK(data)` 返回 `{code,msg,data}`，删除成功用 `api.OK(nil)`。分页用 `api.Page(page, err)` 返回 `{code,msg,data,current,size,total}`，列表直接放在 `data`。
- **字段错误** 表单校验失败时返回 `api.Fail(err)`。HTTP 422 响应的 `msg` 按字段声明顺序显示首条错误，`data` 按字段名保存全部错误消息。
- **业务失败** `api.Fail("请先移除子角色")` 默认返回 HTTP 200 和 `{"code":400,"msg":"请先移除子角色","data":null}`。前端以 `code === 200` 判断业务成功。
- **指定状态** `api.Fail("登录已过期", http.StatusUnauthorized)` 返回 HTTP 401 和 `code: 401`。字符串会直接展示给用户。传入零个或一个 HTTP 状态码。
- **Go 错误** `api.Fail(err)` 通过 `web.Fail` 保留原始错误供上报。[错误处理入口](../register.go) 根据路由名识别插件路由，再调用 [`api.RenderError`](../api/errors.go) 生成 JSON 响应。其他路由沿用应用的错误处理。

在 `go-core` 仓库根目录配置[测试数据库](07-testing.md)后运行 `go test ./tests/feature -run TestAccessMiddlewareAndScopedAPIResponses`。[回归用例](../tests/feature/catchadmin_test.go)

## 错误提示多语言

应用启动时通过 [Laravel 的翻译接口](../translations.go) 注册通用译文和插件译文。插件路由使用 `r.PreferredLocale()` 解析 `Accept-Language`，支持 `en-US,en;q=0.9,zh-CN;q=0.8` 这样的偏好列表。[请求中间件](../register.go) 调用 `lang.WithLocale`，后续校验、错误响应和普通翻译都使用当前请求的语言。

### 配置应用语言

[bootstrap/app.go](https://github.com/catch-admin/go/blob/main/bootstrap/app.go) 注册应用语言文件。`APP_LOCALE` 设置默认语言，`APP_FALLBACK_LOCALE` 设置回退语言，两者默认均为 `zh-CN`。

Laravel for Go v0.5.0 协商请求语言时只考虑应用默认语言和应用注册的语言。如需注册中文和英文，在项目根目录准备 `lang/zh-CN.json` 和 `lang/en.json`。没有应用专属译文时，内容写成 `{}` 即可。在 `lang/lang.go` 中嵌入文件。

```go
package lang

import "embed"

//go:embed *.json
var Files embed.FS
```

在 `bootstrap/app.go` 导入应用语言包（模块名为 `app` 时用 `"app/lang"`），在已有的 `laravel.Options` 中加入 `Translations: lang.Files,`。应用同名键可覆盖包提供的译文。新增语言时在应用和插件的 `lang/` 中各加一份对应的文件。

### 注册插件语言包

以 `announcement` 插件为例，在插件根包嵌入语言文件。`catch:make:plugin` 已按[入口模板](../internal/devtools/generator/templates/plugin/entry.tmpl)生成以下声明。

```go
import "embed"

//go:embed lang/*.json
var locales embed.FS
```

在 `Entry()` 中构造 `plugin.Entry` 时，通过 `Plugin` 字段同时注册接口契约和语言包。

```go
Plugin: plugin.Definition{
    Operations: operations(),
    Locales:    locales,
},
```

文件名使用语言标签。JSON 顶层使用扁平的相对键，注册时自动加上插件 ID 前缀。例如，Go 代码用 `announcement.title`，Vue 模板用 `{{ $t('announcement.title') }}`。语言文件只放可以公开的文字。更新后重新编译 Go 应用并构建前端。

[后端注册语言包](../translations.go)和 [Vue 后台](https://github.com/catch-admin/go/blob/main/frontend/src/locales/catalogs.ts) 统一读取插件的 `lang/*.json`。设置了 `Definition.Locales` 时，至少嵌入一个语言文件，否则插件注册失败。升级前将旧目录 `locales/` 改为 `lang/`，同时更新 `//go:embed lang/*.json` 并重新编译。

翻译变量用 `:title` 这样的占位符，调用时传入对应的名称和值，例如 `api.FieldError("title", "announcement.title_taken", "title", title)`。插件译文的键为空或只含空白、翻译值包含 `{{.` 时，注册会失败。

[中文](../lang/zh-CN.json) 和 [英文](../lang/en.json) 文件用保留前缀 `core.` 定义通用提示，用 Laravel 的英文原文匹配内置校验消息。语言标签无效、重复键或 JSON 格式错误都会导致启动失败。

`lang/zh-CN.json`

```json
{
  "title": "标题",
  "title_taken": "标题「:title」已存在",
  "published": "已发布的公告不可删除",
  "changed": "公告已更新，请刷新后重试"
}
```

`lang/en.json`

```json
{
  "title": "title",
  "title_taken": "The title “:title” is already in use.",
  "published": "Published announcements cannot be deleted.",
  "changed": "This announcement has changed. Refresh and try again."
}
```

### 返回错误

在 `plugins/announcement/announcementerr/errors.go` 集中定义插件错误。固定提示定义为变量，带参数的提示写成有明确参数类型的函数。翻译键、模板参数和 HTTP 状态都留在定义处。[资源错误](../resource/errors.go)和[导入错误](../exceltask/errors.go)也遵循这个约定。

```go
package announcementerr

import (
    "net/http"

    "go.catchadmin.com/catchadmin/api"
)

var (
    Changed = api.NewError(http.StatusConflict, "announcement.changed")
    Published = api.BusinessError("announcement.published")
)

func TitleTaken(title string) error {
    return api.FieldError("title", "announcement.title_taken", "title", title)
}
```

Handler 只传业务参数，调用 `api.Fail`。Model 或业务函数可以直接返回同一个错误，调用方也可以用 `fmt.Errorf("update announcement: %w", err)` 保留错误链。错误渲染时按请求语言选择译文。

```go
if published {
    return api.Fail(announcementerr.Published)
}
if err != nil {
    return api.Fail(err)
}
if taken {
    return api.Fail(announcementerr.TitleTaken(form.Title))
}
```

| 错误 | HTTP | code | data |
| --- | --- | --- | --- |
| `Changed` | 409 | 409 | `null` |
| `Published` | 200 | 400 | `null` |
| `TitleTaken("周报")` | 422 | 422 | `{"title":["标题「周报」已存在"]}` |

需要额外返回公开的结构化数据时，可在错误定义里调用 `api.NewError(...).WithData(details)`。例如 Excel 表头错误的 `data` 保留类型和列名。

响应格式为 `{code,msg,data}`。找不到上述错误的译文时，返回通用状态提示。数据库等内部错误交给 `api.Fail(err)`。经过 `api.RenderError` 的 5xx 错误只显示通用提示，包括自定义 `web.Errorf`。`api.Fail("文案")` 和 `api.FailWithData` 直接输出传入的公开文案，请勿传入内部错误详情。

直接取文本时，导入 `go.laravel.com/lang`，调用 `lang.Get(ctx, "announcement.title_taken", "title", title)`。缺少译文时 Laravel 查找回退语言，仍找不到就返回原键。给特定收件人发送消息时可用 `local := lang.WithLocale(ctx, "en")` 为该次操作指定语言。

消息随数量变化时，在 JSON 中按 `one` 和 `other` 定义译文，用 `:count` 表示数量。用 `lang.Choice(ctx, count, key, key)` 取得译文，两个位置都传同一完整键，由语言文件决定单复数。给错误附加数量时使用 `api.BusinessError(key).WithCount(count)`。

### 表单校验

在表单的 `Rules()` 中用 `validation.For` 组装字段。`Label` 指定字段名称的翻译键，响应中的字段路径仍使用 JSON 字段名。

```go
func (f *Form) Rules() validation.Rules {
    return validation.For(f,
        rule.Field(&f.Title, rule.Bail, rule.Required, rule.Max(128)).Label("announcement.title"),
        rule.Field(&f.Tags, rule.Max(10), rule.Each(rule.Required, rule.Max(32))),
    )
}
```

内联校验用 `r.ValidateInto(&f, rule.Field(&f.Title, rule.Required))`。直接使用 `validation.Validate` 时传入应用上下文。Laravel 翻译消息和字段名后填充 `:attribute`、`:max` 等占位符。

为单条规则指定提示用 `rule.Message(check, key)` 或规则自带的 `.Message(key)`。在自定义规则中使用 `field.Fail(key)`，绑定类型不符时用 `.Invalid(key)`。校验器按消息文本查找译文，传入插件的完整键即可。参见[集成测试](../tests/feature/lang_test.go)。
