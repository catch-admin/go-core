# Excel 任务与 Laravel Go 队列

HTTP Handler 使用 `go.catchadmin.com/catchadmin/exceltask`。简单请求直接执行。只有可能入队的动作才需要登记 Worker 处理函数并接入任务存储。命令行和其他只需要读写 XLSX 的场景可以直接使用 [core/excel](08-excel.md)。

## 统一声明模型导入导出

[Admin 的资源列表](https://github.com/catch-admin/go/blob/main/plugins/admin/routes/excel.go)将业务声明转换为路由、任务和菜单按钮。每个模型资源只需声明一次。

```go
exceltask.Resource("positions", handlers.Position{}).
    Import(requests.ExcelFile).
    Export().
    Async()
```

`Resource` 接收实现 `Name`、`Query`、`Map` 的模型工作表。调用 `Import` 时，工作表也须实现接收 `Map` 返回类型的 `Import`，并提供上传校验函数。可以单独启用导入或导出。缺少导入方法、缺少校验函数或没有选择动作时，声明会在初始化阶段报错。

`Async()` 与 `Sync()` 返回一份 `Registration`。每个动作包含 HTTP 处理函数，导入动作还包含模板处理函数，只有异步动作带 Worker。插件决定如何挂载路由、校验权限和展示菜单。仅有导入回调、使用不同的导入导出行类型或需要自定义数据源时，可直接使用下方入口。

显式[声明接口契约](12-openapi.md#响应和-operation)时，异步导入关联上传函数实际绑定的表单，异步导出关联工作表的筛选类型，两者的响应均为 `exceltask.Submission{}`。模板和固定的 XLSX 结果下载使用 `Download: exceltask.XLSXContentType`。同步导入可能同时返回统计和纠错文件，先核对成功分支再声明。

## 直接注册路由

下面用岗位工作表演示如何手动挂载[路由处理函数](../exceltask/handler.go)。Admin 已通过 `Resource` 注册这三条路由，无需重复添加。示例中的 `router` 是插件接收的 `*routing.Router`，`middleware` 来自 `plugins/admin/middleware`，`web` 来自 `go.laravel.com/web`。先认证，再按动作校验权限，参见 [Admin 路由分组](https://github.com/catch-admin/go/blob/main/plugins/admin/routes/admin.go)和 [Excel 路由](https://github.com/catch-admin/go/blob/main/plugins/admin/routes/excel.go)。

```go
run := exceltask.Async()
sheet := handlers.Position{}
signedIn := router.Middleware(middleware.Authenticate{})
authorized := signedIn.Middleware(middleware.OperationLog{}, middleware.Permission{})

signedIn.Middleware(middleware.Permission{Action: "permission.positions.import"}).
    Get("/positions/template", exceltask.TemplateHandler(sheet)).
    Name("permission.positions.template")
authorized.Limits(web.Limits{Files: 1}).
    Post("/positions/import", run.ImportHandler(sheet, requests.ExcelFile)).
    Name("permission.positions.import")
authorized.Post("/positions/export", run.ExportHandler(exceltask.FromQuery(sheet))).
    Name("permission.positions.export")
```

- [requests.ExcelFile](https://github.com/catch-admin/go/blob/main/plugins/admin/handlers/requests/excel.go) 读取并校验上传文件。导入路由最多接收一个文件。上传函数返回的错误会经过 `OnImportError`。
- `ExportHandler` 用 `r.Validate[F]()` 从请求体读取并校验筛选结构体。上传或筛选校验失败时不会创建任务。
- 在 `Manifest.Permissions` 声明导入和导出权限，并在 `Definition.PermissionActions` 中将 `permission.positions.template` 映射到 `permission.positions.import`，与模板路由上的 `Permission{Action: ...}` 一致。两个异步路由还需[注册异步动作](#注册异步动作)。使用 System 存储时，Worker 会按完整路由名[复查提交人的权限](#任务存储)。

同步执行时，将第一行改为 `run := exceltask.Runner{}` 即可。

## 在业务 Handler 中调用

需要从 URL 查询参数读取筛选条件，或根据每次请求的内容决定是否入队时，在业务 Handler 中直接调用。

以下各行是不同 Handler 的返回语句。`file` 是通过上传校验的 `*web.Upload`，`filters` 是已校验的业务筛选结构体。

```go
return exceltask.Template(r, handlers.Position{})
return exceltask.Import(r, handlers.Position{}, file)
return exceltask.Export(r, exceltask.FromQuery(handlers.Position{}), filters)
return exceltask.Async().Import(r, handlers.Position{}, file)
return exceltask.Async().Export(r, exceltask.FromQuery(handlers.Position{}), filters)
return exceltask.AsyncIf(large).Export(r, exceltask.FromQuery(handlers.Position{}), filters)
```

| 操作 | HTTP 成功响应 |
| --- | --- |
| 模板、同步导出 | 下载 `<Name>-template.xlsx` 或 `<Name>.xlsx` |
| 同步导入全部成功 | `api.OK` 的 `data` 包含 `total`、`succeeded`、`failed` |
| 同步导入有行错误 | 下载 `<Name>-failures.xlsx`，响应头 `X-Import-Succeeded` 和 `X-Import-Failed` 提供计数 |
| 异步提交 | `api.OK` 的 `data.task_id` 为任务记录 ID |

同步文件在内存中生成。让业务按已有的文件大小、查询范围等条件选择执行方式。传给 `AsyncIf` 的条件为假时，使用与默认入口相同的同步响应。

## 导入错误响应

岗位导入请求缺少 `file` 时，[上传校验](https://github.com/catch-admin/go/blob/main/plugins/internal/uploads/validate.go)先返回 HTTP 422，`data.file` 包含字段错误。直接向 `Runner.Import` 传入 `nil` 文件、上传函数返回 `nil, nil` 或返回 `http.ErrMissingFile` 时，[默认错误处理](../exceltask/errors.go)使用「请选择要导入的文件」作为中文提示。

同步导入时，工作簿格式或表头错误默认返回 HTTP 422，前端从响应的 `msg` 读取提示。工作簿格式错误时的中文提示为「请上传有效的 XLSX 文件」。

异步导入在提交时校验上传文件。提交成功后，Worker 读取工作簿时发现的格式或表头错误写入[任务记录](https://github.com/catch-admin/go/blob/main/plugins/system/internal/tasks/store.go)，前端从任务列表的 `error` 字段读取失败原因。

同步导入的表头错误还会返回以下信息。

| `data.kind` | 默认 `msg` 示例 |
| --- | --- |
| `missing_header_row` | 缺少表头，请使用导入模板 |
| `missing_header` | 缺少「岗位名称」列 |
| `duplicate_header` | 「岗位名称」列重复 |

缺少列或列名重复时，`data.column` 给出具体列名。同步导入处理了部分行后遇到系统错误，响应保留原 5xx 状态，`data` 给出中断前的 `total`、`succeeded`、`failed`。计数反映行回调的结果，实际提交和重试规则由业务决定。

在 HTTP Handler 中通过 `OnImportError` 自定义消息、状态码和响应内容。返回 `nil` 沿用默认处理。

```go
return exceltask.OnImportError(func(result excel.Result, err error) *web.Response {
    if header, ok := errors.AsType[*excel.HeaderError](err); ok && header.Kind == excel.MissingHeader {
        return api.Fail("岗位模板缺少"+header.Column, http.StatusUnprocessableEntity)
    }
    if result.Succeeded > 0 {
        return api.FailWithData("请核对已保存的岗位", result, http.StatusConflict)
    }
    return nil
}).Import(r, sheet, file)
```

`exceltask.AsyncIf(large).OnImportError(handle).Import(r, sheet, file)` 也可用于提交阶段。回调仅在 HTTP 请求中运行。Worker 执行失败由任务插件的 `Store.Fail` 处理。单行可纠正的问题仍由 `excel.Reject` 写入纠错文件。

## 业务定义

[岗位工作表](https://github.com/catch-admin/go/blob/main/plugins/admin/handlers/position.go)与[新增表单](https://github.com/catch-admin/go/blob/main/plugins/admin/handlers/requests/position.go)共用校验和写入逻辑。

- `PositionRow` 声明岗位名称、岗位编码、岗位描述、排序、状态五列。模板、导入和导出共用这份定义。
- `Position.Import` 将行数据转换为 `requests.StorePosition`，调用 `validation.Validate(db.Writer(ctx), &form)` 校验。字段校验失败时用 `excel.Reject` 返回行错误。校验通过后调用 `createPosition(ctx, form)`，由该函数构造模型、记录创建人并写入岗位。
- `Position.Query` 和列表接口共用 `positionQuery`，按名称和状态筛选，按 `sort`、`id` 排序。导出忽略列表分页，`Position.Map` 将每个模型转换为 `PositionRow`。

模型导出只需实现 `Name`、`Query` 和 `Map`。[Resource](../exceltask/resource.go) 内部通过 [FromQuery](../exceltask/query.go) 绑定导出。手动接入时，HTTP Handler 和 Worker 都使用 `exceltask.FromQuery(handlers.Position{})`。执行时调用 `Query`，每批读取 1000 条记录，逐条调用 `Map`，异步任务自动上报进度。

已有切片或需要自定义分批方式时，仍可实现 `Name` 和 `Export`，调用 `excel.Export(ctx, dst, rows, opts...)` 或 `excel.ExportBatches`，透传 `opts...` 以报告异步进度。

筛选条件按 JSON 保存，使用公开字段，查询对象在执行时创建。提交和注册时使用相同的具体类型和名称，指针与值需保持一致。Worker 遇到筛选结构体无法识别的 JSON 字段会终止任务，避免忽略条件后扩大导出范围。

## 注册异步动作

Admin 已在[插件入口](https://github.com/catch-admin/go/blob/main/plugins/admin/plugin.go)通过 `routes.Excel.Tasks()` 注册异步动作。手动注册路由的插件需要在 [plugin.Definition](../plugin/definition.go) 中以完整路由名登记。路由和处理函数须由同一个插件声明。处理函数在应用启动时创建，应保持无状态，按调用传入的 `ctx` 获取操作人。

```go
ExcelTasks: map[string]exceltask.Handler{
    "permission.positions.import": exceltask.ForImport(handlers.Position{}),
    "permission.positions.export": exceltask.ForExport(exceltask.FromQuery(handlers.Position{})),
},
```

[应用启动时](../catchadmin.go)注册任务服务和 `exceltask.RunTask`。请求提交时检查动作和插件状态，调用存储创建记录，在事务提交后通过 `queue.Dispatch` 发送任务 ID。Worker 加载任务、恢复 `access.Subject`、复查业务插件启用状态，再调用相应处理函数。文件和函数不会进入队列消息。

## 任务存储

在 `plugin.Definition.ExcelTaskStore` 中为整个应用注册一个 [exceltask.Store](../exceltask/task.go) 实现。[System 的任务存储](https://github.com/catch-admin/go/blob/main/plugins/system/internal/tasks/store.go)管理任务表和任务文件。任务创建时保存默认盘编码，Worker 和下载接口按原盘读取。到期文件由 [`system.excel.prune`](https://github.com/catch-admin/go/blob/main/plugins/system/commands/prune_excel.go) 清理，保留任务记录。

| 方法 | 存储实现负责的工作 |
| --- | --- |
| `Create` | 保存提交人、动作、业务名称、类型和筛选条件。工作表可实现 `TaskName(context.Context) string`，按提交时的语言设置 `Request.Name`，用于任务展示和下载命名。默认沿用 `Name()`。导入时在方法返回前复制源文件，返回任务 ID |
| `Start` | 领取待执行任务，按提交人复查动作权限。返回 `Work`，包含原始请求数据、提交人、导入源文件、输出流和可选进度回调 |
| `Complete` | 根据处理统计更新状态。导出发布结果文件，导入仅在有失败行时发布纠错文件 |
| `Fail` | 记录入队错误或 Laravel 最终失败通知，重复通知保持相同结果。用 `exceltask.HeaderMessage(ctx, header)` 翻译表头错误，向用户展示的摘要应去除内部错误细节 |

[提交任务](../exceltask/runner.go)时，`Request.Action` 取完整路由名。System 的 [`Store.Create` 和 `Store.Start`](https://github.com/catch-admin/go/blob/main/plugins/system/internal/tasks/store.go) 分别负责记录当前登录人和按提交人的身份校验 `task.Action`。这一步不读取 `PermissionActions` 映射。请让异步导入和导出的路由名与各自的权限键一致，否则 HTTP 请求可能通过，任务执行时却因权限不足失败。

Worker 在调用 `Complete` 前关闭输入和输出流。输出关闭失败时会令作业失败。进度回调收到的是累计行数，存储层应覆盖更新。执行中断时，Worker 会补报已处理的行数，最终成功以 `Complete` 为准。Laravel Go 默认只尝试一次。System 的 `Store.Start` 只领取待执行的任务。导入中途失败时，先核对已保存的行，再用剩余数据提交新任务。

数据库队列使用项目中的队列表迁移，配置 `QUEUE_CONNECTION=database`，运行 `go run . queue:work`。Web 和 Worker 需要访问同一份任务存储。选用 Laravel 的 `sync` 连接时，即使调用 `Async()`，队列作业也会在当前进程内执行。

[入口实现](../exceltask/runner.go) · [模型导出](../exceltask/query.go) · [Worker](../exceltask/job.go) · [数据库队列与 HTTP 测试](../tests/exceltask/)
