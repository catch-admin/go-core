# API 开发与 OpenAPI 3.1

新接口先写 Laravel Go Handler 和真实业务类型，在 `plugins/<id>/operations.go` 的 `operations()` 中把类型关联到完整路由名。检查、快照、OpenAPI 和 TypeScript 共用这份声明。查看任意接口可运行 `go run . catch:inspect --route=permission.positions.update --json`。运行开发命令时设置 `APP_ENV=local` 或 `APP_ENV=testing`。

用 `plugin.Operation.Summary` 写操作名称，`Description` 说明调用条件和影响范围。同一路由的多个分支共用一份操作说明。查询参数、请求体和响应结构体的字段可以加 `description:"上级部门 ID，0 表示顶级部门"` 这样的标签。说明会写入 OpenAPI，校验规则保持不变。

## 从业务代码到契约

- 用 `r.Query[PositionFilters]()` 或 `r.QueryInto(&filters)` 读取筛选。分页筛选嵌入 `api.PageParams`，在 [Scope](05-model-lists.md) 里复用查询条件。`api.PageParams` 的 `current` 和 `size` 使用 `omitzero`，序列化请求时省略零值。分页响应包含 `current`、`size` 和 `total`。排序最后加主键，保持翻页、导出和选项顺序一致。
- 创建和编辑的字段及语义相同时共用 `PostForm`。字段不同就按动作定义类型。岗位的更新字段是创建字段的子集，`StorePosition` 直接嵌入 `UpdatePosition`。两边都有独有字段时，可各自嵌入一个公共字段结构。
- 普通表单用 `r.Validate[T]()`。需要当前记录 ID 时先初始化表单，再用 `r.ValidateInto(&form)`。例如更新岗位时设置私有 id，唯一性规则用 `model.Unique[models.Position]().Ignore(in.id)`，通过 `r.WithContext(db.Writer(r))` 校验。只把允许编辑的字段赋给模型。
- 表单 `Rules()` 用 `validation.For` 和 `rule.Field(&f.Name, rule.Required, rule.Max(128))` 为常用规则提供多语言提示。在 go.laravel.com v0.5.0 中，导出的嵌入值结构可独立声明其字段规则，外层为自己的字段定义规则。显式传给 `ValidateInto` 的内联规则替代当前表单的规则，内联字段用 `rule.Field`。跨字段检查和动态范围留在校验函数中，普通 Go 函数可以复用规则。失败交给 `api.Fail(err)`。
- 保持每条新路由有一种稳定的成功结构。岗位列表分页，下拉框用 `getPositionOptions` 读取非分页数组。两者共享查询。启停走独立接口。

岗位的字段组织节选如下。完整实现见 `plugins/admin/handlers/requests/position.go` 和 `plugins/admin/handlers/position.go`。

```go
type UpdatePosition struct {
    id          int64
    Name        string                        `json:"name"`
    Code        validation.Sometimes[*string] `json:"code,omitzero"`
    Description validation.Sometimes[*string] `json:"description,omitzero"`
    Sort        validation.Sometimes[int32]   `json:"sort,omitzero"`
}

type StorePosition struct {
    UpdatePosition
    Status validation.Sometimes[enums.Status] `json:"status,omitzero"`
}

func (in *StorePosition) Rules() validation.Rules {
    return validation.For(in,
        rule.Field(&in.Status, rule.Message(rule.In(enums.StatusEnabled, enums.StatusDisabled), "admin.position.status")),
    )
}
```

## 省略、null 与零值

分别考虑 JSON 编码、请求绑定、运行时校验和文档。显式 Operation 读取公开字段和 JSON 标签，不会调用 Handler、执行 Rules 或读取校验器的私有状态。OpenAPI 合并各分支的查询参数并标为可选，路径参数必填。TypeScript 按分支生成查询类型。下表针对显式声明中的 JSON 字段。

| 写法 | 文档与 TypeScript | 请求处理 |
| --- | --- | --- |
| `Count int` | `count: number`，假设标签为 `json:"count"` | 需要出现时用 `rule.Required`。按原始提交校验，数字 0 和布尔 false 均可通过必填，另用范围规则限制取值 |
| `*string` 无省略标签 | 必须出现，可为 null | 缺失和 null 都可能得到 nil。指针只表达可空，必填校验通常也会拒绝 null。要求键存在但可为 null 时，用 `Sometimes[*string]` 检查 Present，并核对文档对可选性的限制 |
| `*string` 带 `omitempty` | `code?: string \| null` | 适用于省略和清空效果相同的整表单更新 |
| `int` 带 `omitzero` | `sort?: number` | 普通零值无法区分未提交与显式 0 |
| `validation.Sometimes[T]` | 可省略，T 为普通标量时不可传 null | 缺失时 Present 为 false，跳过该字段规则，包括 Required。提交后检查 Value，例如岗位状态省略时默认启用，非法值或 null 返回 422 |
| `validation.Sometimes[*T]` | 可省略且允许 null | 仅在 Present 时赋值。Value 为 nil 可清空。未提交保留原值。若接受 null，避免叠加会拒绝它的规则 |

`omitempty` 和 `omitzero` 控制序列化时省略空值或零值，两者都不会关闭运行时必填校验。响应可能省略的字段在生成类型中有 `?`。非指针的枚举仍按底层标量生成，允许的值以校验为准。条件必填用 `rule.When`，在类型上允许省略，分别测条件成立和不成立。标签无法完整描述所有条件，也无法把 Sometimes 自动标成“键必传且可空”。对这类限制要在接口说明中写明，保留 HTTP 测试。

同一结构体既是请求的一部分又用于响应时，若某个字段允许请求省略、响应始终返回，可以像 `plugin.ScheduleOptions.Blocking` 一样标记 `json:"blocking" request:"optional"`。显式声明生成的请求为 `blocking?: boolean`，响应为 `blocking: boolean`。该标记不控制运行时校验、赋值或序列化。普通表单优先沿用上表的写法。

若输入接受 `null` 而输出固定为非空类型，可以使用 `request:"nullable"`。例如系统配置的 `logo` 必须提交，传 `null` 时保存为空字符串。上传水印使用 `request:"optional,nullable"`，请求为 `watermark?: string | null`，响应为 `watermark: string`。先用 HTTP 测试验证省略、空值和保存结果，普通指针字段已有可空语义。

## 响应和 Operation

当公开 JSON 正好匹配时，直接 `api.OK(position)`。固定投影、聚合和组合结果用命名结构体，选项只查 id、name、status，空结果返回 `[]`。检查序列化本身不会泄露敏感字段，内部字段用 `json:"-"`。工具还会跳过 `deleted_at`。分页用 `api.Page(page, err)`，声明单行类型和 `Page: true`。无数据成功用 `api.OK(nil)`，省略 Response。

以下节选自 Admin 的岗位接口声明，省略了摘要和描述。未指定 `Name` 时，工具根据路由生成类型名。

```go
[]plugin.Operation{
    {Route: "permission.positions.index", Name: "PositionList", Query: requests.PositionFilters{}, Response: models.Position{}, Page: true},
    {Route: "permission.positions.options", Name: "PositionOptionList", Query: requests.PositionOptionFilters{}, Response: []handlers.PositionOption{}},
    {Route: "permission.positions.store", Name: "CreatePosition", Body: requests.StorePosition{}, Response: models.Position{}},
    {Route: "permission.positions.update", Name: "UpdatePosition", Body: requests.UpdatePosition{}, Response: models.Position{}},
    {Route: "permission.positions.template", Download: exceltask.XLSXContentType},
    {Route: "permission.positions.import", Body: requests.ExcelUpload{}, Response: exceltask.Submission{}},
    {Route: "permission.positions.export", Body: requests.PositionFilters{}, Response: exceltask.Submission{}},
}
```

在插件根目录的 `plugin.go` 中用 `Operations: operations()` 注册契约。同一路由有多个分支时，分别指定不同的 `When` 和唯一的 `Name`。无需重复写 HTTP 方法、路径、权限或校验规则。注册只构造类型零值，不能读库或执行外部操作。跨包使用的请求和响应类型按需导出，直接引用 Handler 实际使用的类型。

固定文件下载用 `Download` 填写成功响应的媒体类型，省略 `Response` 和 `Page`。生成类型直接取 `Operations['permission.positions.template']['response']`（`Blob`）。声明只影响契约，需在 HTTP 测试中核对实际的 `Content-Type` 和文件内容。异步提交取 `response.data.task_id`，任务完成后再下载结果。

通知列表和批量已读复用 `NotificationRange`。列表查询的 `through_id` 可省略，批量已读请求体要求正整数，`category` 两处均可省略。摘要仅在请求分类统计时返回 `by_category`，无未读项时返回空对象。

- Admin 部门和角色列表直接声明实际的树类型，例如 `Response: []*tree.Node[models.Department]{}`。递归节点在 OpenAPI 中用 `$ref` 引用，TypeScript 复用同一节点类型。菜单列表还包含权限键，使用 Handler 返回的 `MenuList`。角色的 `department_ids` 和 `permission_ids` 只出现在详情响应中。
- 表单的可选字段要核对省略后的写入行为。例如部门编辑省略上级、联系方式和排序均保留原值，传 `null` 清空联系方式，传 `0` 重置排序。前端用 `Required` 约束完整表单，保留允许清空的 `null`。
- Monitor 的 `options.Settings` 同时用于设置更新请求和成功数据。[更新校验](https://github.com/catch-admin/go/blob/main/plugins/monitor/handlers/requests/setting.go)要求 23 项全部填写。其中 17 项为数值，12 项用 `number` 校验范围，3 项用 `critical` 校验告警阈值，`event_days` 和 `evidence_days` 各有独立的保留天数规则。详情响应 `handlers.SettingDetail` 还包含 `limits`。
- 审计规则启停请求的 `enabled` 必须是布尔值，允许 `false`，拒绝 `null`。规则详情的 `policy` 和规则选项的 `template.policy` 使用 `RulePolicy`，其中 `aggregate` 是结构体，`defaults` 是 `map[enums.AuditType]RuleDefaults`。审计证据 payload 的键由事件决定，使用可空的 JSON map，生成 `Record<string, unknown> | null`。结构确定的外层数据仍按字段生成。

### 同一路由的不同分支

省略 `When` 表示默认分支。工具按以下约定生成契约，运行时仍由 Handler 判断分支。

- `When: "group=upload"` 匹配路径里的 `{group}`。每个分支都对同一路径参数指定值时，OpenAPI 会为该参数列出枚举，并在请求和响应 Schema 上标记 `x-catchadmin-when`。TypeScript 可用 `Extract<Operations['permission.settings.update'], { path: { group: 'upload' } }>` 取得该组的输入和输出。标准 OpenAPI 客户端可能只识别 `anyOf`，需自行核对分组。
- `When: "share_minutes"` 按查询键是否存在选择分支。该分支的 `Query` 必须声明这个字段。文件下载接口的 OpenAPI 将 `share_minutes` 标为可选，TypeScript 的分享分支 `FileShareQuery` 要求 `share_minutes: string`。默认分支用 `Download: "*/*"` 表示实际文件类型由下载内容决定，分享分支返回 JSON。按查询键的具体值匹配时使用 `key=value`。

## 在应用内读取 OpenAPI

插件可以直接用 `catchadmin.From(ctx).OpenAPI()` 取得完整的 OpenAPI 3.1 JSON。方法签名为 `OpenAPI() ([]byte, error)`，生产环境也可用。它与全量 `catch:gen:api` 共用路由前缀、类型解析、引用解析和校验逻辑，无需读写 `docs/api/openapi.json`。

每个应用首次调用时构建一次，缓存文档或错误。每次成功调用都返回独立的字节副本。频繁检索时，可在应用内保存解析结果。若校验失败，方法返回 `nil` 和首条错误。在开发环境执行 `catch:gen:api --dry-run --json` 查看完整诊断。

文档包含所有已注册插件的路由。启停插件不会改变文档。向用户展示或执行业务操作前，调用 `catchadmin.From(ctx).ProviderActive(ctx, id)`，检查返回的状态和错误，再按业务接口的权限要求鉴权。修改路由或接口声明后，重新编译并启动应用以加载新契约。

## 生成、消费与验收

在项目根目录运行下列命令。可用 `go run .` 替代 `laravel`。新资源先按[开发命令](11-dev-commands.md)注册并重新编译应用。

```sh
laravel catch:inspect --route=permission.positions.options --json
laravel catch:gen:api --plugin=admin --dry-run --json
laravel catch:gen:api --plugin=admin --json
laravel catch:gen:types --plugin=admin --json
laravel catch:check --plugin=admin --json
go -C plugins test -count=1 ./admin/...
laravel catch:check --plugin=admin --verify --dry-run --json
laravel catch:check --plugin=admin --verify --json
```

查看 `data.plugins[].id` 和 `routes[].operations` 确定归属和输入输出。全量 OpenAPI 在 `docs/api/openapi.json`，指定插件写入 `docs/api/<id>.json`。页面临时状态单独维护。保存时只构建对应动作的请求，避免把整个表单传给更新函数。

以下示例采用 [Admin 的 `web/api.ts`](https://github.com/catch-admin/go/blob/main/plugins/admin/web/api.ts) 的目录布局，仅展示如何从 `Operations` 提取类型。该文件从 `./types/api.generated` 导入类型。`catch:make:crud` 生成的[请求文件](../internal/devtools/generator/templates/crud/api.tmpl)位于 `web/api/<资源>.ts`，相对路径为 `../types/api.generated`。

```ts
import type { Operations } from './types/api.generated'

type CreatePositionInput = Operations['permission.positions.store']['body']
type UpdatePositionInput = Operations['permission.positions.update']['body']
type Position = Operations['permission.positions.show']['response']['data']
type PositionOptions = Operations['permission.positions.options']['response']['data']
```

1. 静态检查核对路由、分支、名称、声明与权限映射。生成后核对 required、nullable、分页和操作权限。HTTP 200 可同时描述成功和业务失败，按 `code === 200` 取成功数据。
2. [HTTP 测试](07-testing.md) 用隔离数据库验收缺失、null、零值、条件必填、422、业务失败、认证、权限、空数组与实际 JSON，包含禁止返回的字段。
3. 在 `frontend/`运行类型检查与构建。`--verify` 比较已有生成文件，检查 `issues`、步骤、跳过项和 `partial`。检查器识别到插件通过相对路径导入或重新导出本插件的生成类型，但文件缺失时，普通检查和验证都会报 `api_types_missing`。先生成，再验证。
4. 发布前按[快照与升级检查](11-dev-commands.md#快照与升级检查)比对契约。`Operation.Name` 不写入快照，改名后还需核对生成的 TypeScript 类型及其调用方。

## 出现 `unknown_operation` 时

接口类型只来自 `plugin.Operation`。缺少声明时，`issues[]` 给出路由名 `route` 和原因 `missing_declaration`。OpenAPI 仍保留路径、鉴权和权限信息，成功响应只包含说明。TypeScript 中对应的 `Operations` 条目为 `unknown`。警告不改变接口的运行行为。

1. 用 `laravel catch:inspect --route=permission.positions.store --related --json` 定位 Handler 和调用方，替换为警告中的路由名。
2. 核对真实的请求、响应和 HTTP 测试，在插件根目录的 `operations.go` 补齐声明。[Excel 任务](09-tasks.md) 同样需要声明。含 `web.Upload` 的请求使用 `multipart/form-data`，上传字段对应 `File`。
3. 重新生成 OpenAPI 和 TypeScript。两个命令的 JSON 报告中，按插件计算 `routes - declared_routes` 即可得到缺少声明的路由数。

`catch:check:upgrade` 不报告 `unknown_operation`。如果基准中有接口声明，当前同名路由找不到相同 `When` 的分支，命令会报 `operation_removed`。整条路由缺失时报 `route_removed`。`invalid_snapshot` 表示基准文件不符合快照格式，例如接口对象包含未定义的字段。

## OpenAPI 文件约定

生成器使用 [kin-openapi](https://github.com/getkin/kin-openapi) 生成 [OpenAPI 3.1.0](https://spec.openapis.org/oas/v3.1.0.html) 文档。`openapi3gen` 从 Operation 引用的 Go 类型生成 Schema，再处理 Laravel Go 的字段语义、分页、权限和条件分支。接口查询、类型生成与升级检查共用这些 Schema。插件只需声明 `plugin.Operation`，无需导入生成库。

`catch:gen:api` 在写入前解析引用并校验文档，`--dry-run` 也执行校验。若出现 `invalid_openapi`，命令以非零状态退出，保留已有文件。根据 `issues[].message` 检查冲突路径或无效引用。可选请求体可以省略 `requestBody.required`，按规范默认值为 `false`。

每个接口都引用 `components.parameters.AcceptLanguage`。客户端可发送 `Accept-Language: zh-CN` 请求简体中文，或发送 `Accept-Language: en` 请求英文。省略请求头时使用应用默认语言。切换语言会影响已接入翻译的文本，例如错误消息 `msg` 和 422 响应中 `data` 下的字段提示。状态码和响应结构保持一致，接口摘要也保持原文。切换语言无需重新生成文档。

[生成器](../internal/devtools/contract/api.go) 的映射规则如下。

| 来源 | OpenAPI 字段 |
| --- | --- |
| 路由名、所属插件 | `operationId`、`tags`。同一路由的后续方法在 ID 后追加小写方法名 |
| Handler、路由权限 | `x-catchadmin-handler` 记录 Handler。仅当[识别到授权中间件](../internal/devtools/contract/contracts.go)时才写入 `x-catchadmin-permission`，优先取非空的 `PermissionActions[route.Name]`，否则取路由名。Handler 内部的授权逻辑需单独核对 |
| 通过 `MiddlewareContracts` 识别的认证、授权中间件 | 认证写入 `security` 的 `bearerAuth` 和 401 响应，权限检查增加 403 响应 |
| 已知的响应结构 | `responses.200` 描述成功及业务失败，`422` 引用 `components.responses.Validation`，`default` 引用 `components.responses.Error` |
