# 插件注册

每个插件在 `plugins/<id>/` 根目录放置 `plugin.go` 和 `operations.go`。前者用 `Entry() plugin.Entry` 组合 `Manifest` 与 `Definition`，通过 `Operations: operations()` 注册后者返回的 `[]plugin.Operation`。在[插件清单](https://github.com/catch-admin/go/blob/main/plugins/plugins.go)的 `All()` 中列出插件入口，应用通过 `catchadmin.ServiceProvider(plugins.All()...)` 加载。[目录约定](https://github.com/catch-admin/go/blob/main/plugins/README.md) · [后台管理插件](https://github.com/catch-admin/go/blob/main/plugins/admin/plugin.go) · [应用入口](https://github.com/catch-admin/go/blob/main/bootstrap/app.go)

| 改动 | 注册契约 |
| --- | --- |
| `Manifest.ID / Version / Core` | ID 匹配 `^[a-z][a-z0-9]*$`。`Version` 用严格 SemVer，可带前缀 `v`。填写 `Core` 时，版本约束必须匹配 [`plugin.ContractVersion`](../plugin/manifest.go)（`0.1.0`）。`plugin.Version` 与该常量同值。 |
| `Manifest.Title / Description` | 可选的显示名称和用途说明，JSON 字段为 `title` 和 `description`。插件管理页在标题为空时显示 ID。依赖和启停始终使用 ID。 |
| `Manifest.Requires` | 键为依赖插件 ID，值为版本约束。使用 Admin 中间件的其他插件须在此声明对 `admin` 的依赖。依赖先注册，就绪插件按 ID 排序。环、缺失依赖、版本冲突均阻止启动。 |
| `Permissions / Menus` | 权限键全局唯一。引用外部插件的权限键须在 Requires 声明其所有者。菜单名和非空的完整菜单路径各自唯一。子菜单的相对路径按父级路径拼接。 |
| `Manifest.PermissionTitles` | 可选。用权限键映射独立按钮的默认标题，JSON 字段为 `permission_titles`。键须已在本插件的 `Permissions` 中声明。未指定标题时显示权限键，已导入的标题保持不变。 |
| `Manifest.PermissionMenus` | 可选。将本插件的独立权限键映射到页面的 `Menu.Name`，JSON 字段为 `permission_menus`。目标页面须有 `Component`，跨插件时须在 `Requires` 中直接声明页面所属插件。同一权限不能同时放入本插件的 `Menu.Actions`。 |
| `Menu.Icon / Hidden / Meta` | `Icon` 指定图标，`Hidden` 控制菜单显隐。`Meta` 用 [plugin.MenuMeta](../plugin/manifest.go) 声明链接、页面缓存、标签、徽章、高亮路径和打开方式。 |
| `Menu.Actions` | 每项 `plugin.MenuAction` 声明操作标题和权限键，JSON 字段为 `actions`。菜单消费者按权限筛选操作，Admin 的 `middleware.Permission{}` 用路由名匹配权限键。 |
| `Definition.Routes` | 传入 `func(*routing.Router)`，例如 `plugin.Definition{Routes: routes.Admin}`。回调通过 Laravel Router 注册命名路由和中间件。[示例](04-http-access.md) |
| `Definition.MiddlewareContracts` | 提供中间件的插件用 `Middleware` 登记实例，用 `Authentication` 或 `Authorization` 标记用途。路由仍需显式挂载中间件。其他插件复用时无需重复登记。 |
| `Definition.Locales` | 可选。传入包含 `lang/*.json` 的文件系统，注册时自动给相对键添加插件 ID 前缀。新插件默认嵌入中英文文件，`core` 是保留命名空间。见[错误提示与语言选择](04-http-access.md)。 |
| `Definition.Ticks` | 可选。用 `[]laravel.Tick` 在匹配的常驻进程内按间隔运行。 |
| `Definition.ScheduledCalls` | 可选。用 `[]plugin.ScheduledCall` 注册由 Laravel 调度器执行的函数。 |
| `Definition.ScheduleHandlers` | 可选。按本地名称登记动态调度处理器，供 `LoadScheduledTasks` 加载的计划调用。 |
| `Definition.LoadScheduledTasks` | 可选。提供动态计划。运行 `schedule:run`、`schedule:work` 或 `schedule:list` 时，只调用已启用插件的加载函数。 |
| `Definition.ExcelTasks` | 可选。以本插件的完整路由名登记 [Excel 队列处理函数](09-tasks.md)。 |
| `Definition.ExcelTaskStore` | 可选。由一个插件为整个应用提供任务持久化和私有文件读写。 |
| `Definition.Operations / PermissionActions` | 每条路由用 [Operation](12-openapi.md) 关联实际请求和响应类型。缺少声明时，`catch:check` 报告 `unknown_operation` 警告。`PermissionActions` 记录复用的权限键。 |
| `Definition` 其他贡献 | 迁移、种子、命令和监听器分别填入 `Migrations`、`Seeders`、`Commands`、`Listeners`。 |

[`catch:check`](../internal/devtools/verify/check.go) 按名称查找每个已登记的认证或授权中间件的提供者。路由所属插件可以自行提供，或在 `Manifest.Requires` 中直接声明至少一个对应提供者，否则报 `missing_dependency`。例如，`mall` 使用 `member` 提供的认证中间件时，直接依赖 `member` 即可。授权中间件必须排在认证中间件之后。

用 `plugin.Definition{Commands: []laravel.Command{&RefreshAnnouncements{}}}` 注册命令。命令类型实现 `Name`、`Description` 和 `Run`，按需实现 `Arguments`、`Aliases` 和 `Flags`。Laravel 解析参数和别名，调用 `Run` 前会检查插件状态。以结构体指针注册的命令每次调用时浅拷贝接收者，flag 通常绑定到接收者字段。[命令适配](../plugin/command.go) · [菜单同步命令](https://github.com/catch-admin/go/blob/main/plugins/admin/commands/sync_menus.go)

`plugin.NewCatalog(entries...)` 可单独检查插件清单、依赖、中间件契约和插件之间的名称冲突。校验时使用临时 Router，应用挂载路由时再次调用路由回调。回调应只注册路由，保持结果一致且无外部副作用。与 Laravel 内置命令重名、使用框架保留的 flag 等问题在创建应用时报告。[注册校验](../plugin/catalog.go) · [冲突测试](../tests/plugin/catalog_test.go)

## 定时任务

用具名字段初始化 `plugin.Definition`，按需声明以下任务。

`Ticks` 和 `ScheduledCalls` 留空时仍可通过 `LoadScheduledTasks` 提供动态计划。使用 `schedule:work` 时，修改动态计划后需要重启调度进程。

```go
plugin.Definition{
    Ticks: []laravel.Tick{{
        Name:  "server.sample",
        Every: time.Minute,
        When:  func(h laravel.Host) bool { return h.IsServer() },
        Run:   collectSample,
    }},
    ScheduledCalls: []plugin.ScheduledCall{{
        Name: "audit.scan",
        Run:  scanLogs,
        Configure: func(t *schedule.Task) {
            t.EveryMinute().OnOneRunner().WithoutOverlappingFor(5 * time.Minute)
        },
    }},
}
```

示例中的两个业务函数签名均为 `func(context.Context) error`。`laravel` 和 `schedule` 分别来自 `go.laravel.com` 和 `go.laravel.com/schedule`。

- 两类任务共用插件内的名称，要求非空、唯一，仅含小写字母、数字、点、短横线和下划线。注册时自动添加插件 ID 前缀，例如 `monitor.audit.scan`。其他任务应避开此前缀。[声明校验](../plugin/schedule.go)
- 每个匹配的进程独立执行 Tick。计划任务需要部署侧每分钟调用 `schedule:run`，开发时可使用 `schedule:work`。多节点使用示例中的锁时，各节点应共享数据库或 Redis 锁存储和前缀。
- 自动加载的动态计划只需注册一次。自定义调度表可调用 `catchadmin.From(ctx).RegisterScheduledTasks(ctx, s)`。对同一调度表重复加载同名任务会报错。
- `Configure` 必填，在 Laravel 构建调度表时配置频率、条件和锁。请显式指定频率，省略时沿用框架默认的每分钟一次。注册时保留完整任务名和插件启停条件。[执行规则](03-lifecycle.md)

## 系统配置入口

在插件的 `plugin.Manifest.Settings` 中声明配置标签，每个标签指向一个 Vue 页面。例如 Monitor 的声明为

```go
Settings: []plugin.Setting{
    {Name: "monitor", Title: "监控配置", Component: "/plugins/monitor/setting", Sort: 60},
},
```

`Name` 在目录中全局唯一，以小写字母开头，可包含小写字母、数字、下划线和短横线。`Component` 必须在 `/plugins/<当前插件 ID>/` 下。[System](https://github.com/catch-admin/go/blob/main/plugins/system/handlers/setting.go) 从启用的插件清单汇总标签，按 `Sort` 升序返回。停用后入口隐藏，已存配置保留。

前端按需加载 [Monitor 配置页](https://github.com/catch-admin/go/blob/main/plugins/monitor/web/pages/setting/index.vue) 这样的本地组件。插件自行获取动态选项、校验和提交表单，可通过 `dirty(boolean)`、`saving(boolean)` 事件向外层报告未保存状态和提交状态。新增组件需随前端构建发布。已有组件随插件启停生效。

插件通过独立接口读写自己的配置，服务端单独校验访问权限。使用共享配置包时声明对 Admin 的依赖，并使用独立的分组名。单独声明 `Manifest.Settings` 即可[注册页签](../tests/plugin/catalog_test.go)，无需在 `Requires` 中声明 `system`。系统配置页面由 System 提供，启用后会读取各已启用插件的页签。参见 [Monitor 设置接口](https://github.com/catch-admin/go/blob/main/plugins/monitor/handlers/setting.go) 和 [共享配置存储](https://github.com/catch-admin/go/blob/main/plugins/system/README.md#系统配置)。

## 菜单声明

例如，Monitor 通过 `PermissionMenus: map[string]string{"monitor.settings.show": "SystemSetting"}` 将查看按钮放到 System 的系统配置页面下。跨插件挂载按钮时，[清单校验](../plugin/catalog.go)要求直接依赖目标页面所属插件，因此 Monitor 在 `Requires` 中声明了 `system`。权限仍归 Monitor 所有，停用 Monitor 后授权失效。未指定页面的独立按钮仍放在根节点。

```go
Menus: []plugin.Menu{
    {Name: "Help", Title: "使用手册", Icon: "ri:book-line",
        Meta: plugin.MenuMeta{Link: "https://example.com/help"}},
    {Name: "Report", Title: "月报", IsIframe: true, Path: "/outside/iframe/report",
        Meta: plugin.MenuMeta{Link: "https://example.com/report", ShowTextBadge: "New"}},
},
```

外链只填 `Meta.Link`。内嵌页同时设置 `IsIframe` 和唯一的 `/outside/iframe/<标识>` 路径。两类链接都要求 HTTP(S) 绝对地址，禁止携带账号密码、组件、子菜单和按钮。

站内菜单的 `Path` 可以相对于父目录，`Component` 使用本地绝对路径。注册时用 `IsLocalMenuPath` 校验拼接后的路径和组件，查询参数与片段会导致注册失败。内嵌页路径使用 `IsIframePath` 校验。[菜单配置](https://github.com/catch-admin/go/blob/main/plugins/admin/README.md#菜单配置)
