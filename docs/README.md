# CatchAdmin Core · 任务索引

在项目根目录执行 `go list -m -f '{{.Dir}}' go.catchadmin.com/catchadmin`，可在返回目录的 `docs/` 中查看对应版本的开发文档和示例。插件代码位于项目的 `plugins/<id>/` 目录。

| 改动 | 查阅 |
| --- | --- |
| 应用启动与插件注册 | [架构与代码入口](01-architecture.md) |
| 新增插件、清单、菜单、依赖 | [插件目录约定](https://github.com/catch-admin/go/blob/main/plugins/README.md) · [插件声明](02-plugins.md) |
| 插件 Vue 页面、公开和登录后通用路由 `web/route.ts` | [前端页面与路由](https://github.com/catch-admin/go/blob/main/plugins/README.md#前端页面与路由) |
| 热启停、命令、事件监听 | [生命周期](03-lifecycle.md) |
| 路由、身份、操作授权、错误响应 | [HTTP 契约](04-http-access.md) |
| 普通 Go 模型的列表、筛选、排序 | [模型列表](05-model-lists.md) |
| 按主体限制行和字段、批量写入、组树 | [表资源](06-table-resources.md) |
| XLSX 模板、逐行导入、分批导出、失败明细 | [Excel](08-excel.md) |
| HTTP 同步下载、链式异步导入导出、队列和任务存储 | [Excel 任务](09-tasks.md) |
| 在业务里发送通知、查看 Excel 结果、查询与标记已读 | [站内通知使用指南](10-notifications.md) |
| 在业务项目中安装或更新官方 Skills | [Agent 开发环境](11-dev-commands.md#agent-开发环境) |
| 用 `laravel catch:*` 定位接口、生成插件和 CRUD、导出类型 | [开发命令与 Agent 使用流程](11-dev-commands.md) |
| 写原生 Handler、复用业务类型声明 Operation、生成 OpenAPI 和 TypeScript | [OpenAPI 生成规范](12-openapi.md) |
| 比较发布前后的接口、权限和迁移文件 | [快照与升级检查](11-dev-commands.md#快照与升级检查) |
| 选测试包、配置测试库、运行回归 | [测试命令](07-testing.md) |
