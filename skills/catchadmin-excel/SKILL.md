---
name: catchadmin-excel
description: 为 CatchAdmin 业务资源接入 XLSX 模板、导入导出和纠错文件，排查 Excel 异步任务的结果下载与通知。
---

# 接入 Excel 导入导出

只读写工作簿时用 `excel` 包。HTTP 接口用 `exceltask`。模型资源通过 `exceltask.Resource(...).Export().Sync()` 同步导出，需排队、跟踪进度或稍后下载时将末尾的 `Sync()` 换成 `Async()`。异步执行需要任务存储和可用的队列。

## 工作表和动作

以下示例取自 `plugins/admin/routes/excel.go` 的岗位资源，按需选择动作。

```go
exceltask.Resource("positions", handlers.Position{}).
    Import(requests.ExcelFile).
    Export().
    Async()
```

- 模型工作表实现 `Name`、`Query`、`Map`。`Query` 复用列表筛选和稳定排序，忽略分页，按导出动作限定数据。`Map` 显式选择可导出的字段。
- `Import` 使用实际上传校验函数，工作表的 `Import(ctx, row) error` 接收与 `Map` 返回值相同的行类型。校验列、行值、关联归属和写权限。可纠正的行错误用 `excel.Reject` 返回可公开的提示，其他错误终止导入，已写入的行可能保留。
- 纯导入、自定义数据源或导入导出使用不同行类型时，模板用包函数 `exceltask.TemplateHandler(sheet)`。同步执行用 `run := exceltask.Runner{}`，异步用 `run := exceltask.Async()`。按需挂载 `run.ImportHandler(sheet, upload)` 或 `run.ExportHandler(exporter)`。

在项目根目录运行 `go list -m -f '{{.Dir}}' go.catchadmin.com/catchadmin`，在返回目录下查阅 `docs/08-excel.md` 和 `docs/09-tasks.md`。

## 连接路由与任务

业务插件使用 Admin 中间件时，在 `Manifest.Dependencies.Plugins` 或原有 `Manifest.Requires` 中直接声明 `admin`，先挂 `middleware.Authenticate{}` 再挂 `middleware.Permission{}`。模板复用导入权限时，让 `Permission{Action: key}` 与 `Definition.PermissionActions` 的映射一致。补齐菜单、动作权限和 `operations.go`。

将处理函数挂到命名路由。异步动作还须由路由所属插件在 `Definition.ExcelTasks` 中以完整路由名登记，否则提交时会在创建任务前失败。

- 使用 `Resource` 时，遍历 `Registration.Actions`，挂载每个 `a.Handle`，仅导入另挂 `a.Template`。当 `a.Task != nil` 时登记 `*a.Task`。
- 手动挂载 `Runner` 时，异步导入登记 `exceltask.ForImport(sheet)`，异步导出登记 `exceltask.ForExport(exporter)`。提交与登记使用相同的具体类型和工作表名称，指针与值也要一致。模型查询导出两处都用 `exceltask.FromQuery(sheet)`。

同步下载用 `Download: exceltask.XLSXContentType`。同步导入全成功返回统计，存在行错误时下载纠错文件并读取 `X-Import-Succeeded`、`X-Import-Failed`。表头错误另按 HTTP 错误处理。

异步提交声明 `Response: exceltask.Submission{}`，原始 JSON 中的任务编号为 `data.task_id`。整个应用最多注册一个 `ExcelTaskStore`。确认队列驱动和 Worker 加载的插件。使用 System 的任务存储时，先确认 System 已启用，再核对以下行为。

- 执行时按完整路由名 `task.Action` 复查授权。异步导入、导出路由名应与实际权限键一致，不能依赖 HTTP 的 `PermissionActions` 自动映射。工作表的 `Query` 和 `Import` 还要按恢复的提交主体、当前动作限定行和字段。
- 提交时记录默认盘，导入源文件和任务输出都写入该盘。任务存储不强制使用私有盘。处理敏感数据前核对默认盘和对象访问策略，防止绕过下载接口直接读取文件。
- 默认前缀下，`GET /admin/excel-tasks/{id}/download` 无需单独授予下载权限。管理员登录后通过该接口只能下载本人已完成任务的导出结果或导入纠错文件，已清理的文件无法下载。

System 任务存储自动通知提交人。缺少通知时按任务编号核对完成状态、提交人、System 监听器和后台写入日志，避免重复派发。详见上述模块目录下的 `docs/10-notifications.md`。

## Vue 后台

- 异步提交用 `@/api/excel` 的 `importExcel` 或 `exportExcel`。`adminRequest` 已解包，直接取 `const { task_id } = await importExcel(resource, file)`。
- 同步导入需保留响应头，按响应类型处理 JSON 统计、纠错文件和错误。现有 `importExcel` 只处理异步回执，`adminRequest` 的 Blob 返回值不含响应头。
- 默认导出处理器从 POST 请求体绑定筛选条件。用 `Operation.Body` 和前端 `data`，别照搬列表请求的 `params`。可参考 `plugins/admin/web/api.ts`，用生成的导出 body 扩展 `ExcelExportFilters`。
- 异步任务可复用 `useTable` 的 `core.excel`。布尔开关默认检查 `permission.<resource>.<action>`，其他命名传完整权限键。`ExcelImport` 已含模板下载，单独按钮可用 `@/api/excel` 的 `downloadTemplate(resource)` 取得 Blob。核对资源路径、按钮权限与后端实际注册一致。

## 验收

- 在两页以上的数据中筛选并导出，检查全部匹配行、顺序和敏感字段。列表与导出分别授权。对导入覆盖空表、缺列、重复表头和部分行失败。
- 分别断言提交、执行、失败记录和纠错文件。测试入队后撤权、本人下载成功、访客和其他管理员无法下载。使用 System 时还要看 `plugins/system/tests/excel_task_test.go`，岗位查询在 Admin，文件断言在 System。
