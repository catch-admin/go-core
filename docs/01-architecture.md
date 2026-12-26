# 架构与代码入口

## 应用启动与插件注册

1. 在 [plugins/plugins.go](https://github.com/catch-admin/go/blob/main/plugins/plugins.go) 的 `All()` 中列出插件入口。项目默认注册 Admin、System 和 Monitor。[bootstrap/app.go](https://github.com/catch-admin/go/blob/main/bootstrap/app.go) 通过 `catchadmin.ServiceProvider(plugins.All()...)` 加载清单。
2. [应用注册时](../catchadmin.go)，`plugin.NewCatalog` 校验插件声明、依赖和命名路由，按依赖排序。每个应用有独立的 `Runtime`。
3. [registerPlugins](../register.go) 依次注册迁移、种子、命令、事件监听器、[定时任务](02-plugins.md#定时任务)和路由。路由回调接收配置好的 `*routing.Router`，按业务需要挂载中间件。提供认证或授权中间件的插件在 `MiddlewareContracts` 中登记用途。

添加插件时，用 [Manifest](../plugin/manifest.go) 声明标识、版本、依赖、菜单和权限键，用 [Definition](../plugin/definition.go) 注册实现。参见[插件声明](02-plugins.md)和 [Admin 路由](https://github.com/catch-admin/go/blob/main/plugins/admin/routes/admin.go)。Laravel for Go 依赖版本见 [go.mod](../go.mod)。

## 请求执行与插件状态

`catchadmin.From(ctx)` 取当前应用的运行时。`Catalog()` 查启动时校验过的声明，校验清单无需连接数据库。后台路由在请求开始时读取一次插件启用状态，鉴权和导航共用这次读取结果。命令、监听器和定时任务在各自执行时检查状态。[运行时测试](../tests/feature/catchadmin_test.go)

`catchadmin.From(r).Application()` 返回已绑定的 `*laravel.App`，可用 `ServeHTTP` 在进程内调用路由并执行中间件。首次处理插件请求时，[请求中间件](../register.go) 通过 `http.ServerContextKey` 取得 HTTP 服务。只有服务的 Handler 是同一 `Runtime` 所属的 `*laravel.App` 时才会自动绑定。绑定前该方法返回 `nil`。

## 业务时区

用 `APP_TIMEZONE` 设置业务时区，默认 `Asia/Shanghai`。可填 `UTC` 或 IANA 时区名。无效时区和 `Local` 会使启动失败。修改后重启相关进程。

插件通过 `catchadmin.Location(ctx)` 复用应用的业务时区。例如 `date.Now(ctx).In(catchadmin.Location(ctx))` 取得业务时间。自然日区间从当地零点到下一天零点，用 `AddDate(0, 0, 1)` 计算上界，再转 UTC 查询。数据库时间、Go 的 `time.Local` 和 Laravel 的 UTC 调度基准保持不变。

## 插件管理页

系统管理插件在 `routes/admin.go` 声明后台路由。以插件管理为例，`GET /admin/plugins` 从 `Catalog().Entries()` 取得全部插件的清单，再用 `List(ctx)` 标记启用状态和启停限制。管理页展示接口返回的标题和描述。`catchadmin_plugins` 表按插件 ID 保存启用记录。生效条件见[插件启停](03-lifecycle.md)。[后台路由](https://github.com/catch-admin/go/blob/main/plugins/system/routes/admin.go) · [管理接口](https://github.com/catch-admin/go/blob/main/plugins/system/handlers/plugins.go) · [插件管理页](https://github.com/catch-admin/go/blob/main/plugins/system/web/pages/plugins/index.vue)
