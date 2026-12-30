---
name: catchadmin-plugin
description: 创建、安装或装配 CatchAdmin 业务插件，排查插件启停和依赖，接入事件、通知与系统配置入口。
---

# 接入业务插件

先查看 `bootstrap/app.go` 中的 `catchadmin.ServiceProvider(...)` 和 `plugins/plugins.go` 中的 `Entry()` 调用。在项目根目录用 `go run . catch:inspect --json` 查已编入的插件，用 `go run . catch:plugin:list` 查启用状态。开发命令仅在 `APP_ENV=local` 或 `APP_ENV=testing` 时注册。给现有插件增加资源时沿用该插件的入口，按需查 `catchadmin-crud`。

## 自建插件

以公告插件为例，替换 ID 和标题。ID 以小写字母开头，只含小写字母和数字。生成器拒绝 Go 关键字及 `core`、`main`、`internal`、`vendor`、`testdata`、`init`。`plugin_id_hint` 只是命名建议。

```sh
go run . catch:make:plugin announcement --title=公告管理 --register --dry-run --json
```

- 检查目录、Git 跟踪状态、同名插件和 `files`。需要写入时去掉 `--dry-run`。遇到 `file_conflict` 先保留并核对本地改动。`--register` 向 `plugins/plugins.go` 添加导入和 `Entry()`。遇到 `registration_conflict` 或动态装配入口时，保留原逻辑，按需单独生成再接入。
- 独立开发非内置插件时，共用 `plugins/go.mod`。确认项目仓库未跟踪该插件目录后，仅在项目仓库的 `.git/info/exclude` 追加对应的 `/plugins/announcement/`，生成后在插件目录初始化 Git。已有独立仓库直接克隆到目标目录。提交公共骨架时排除仅供联调的导入、注册和依赖变更。
- 插件翻译放在 `lang/*.json`。升级时同步修改旧目录和 `//go:embed lang/*.json`，保留 `Definition.Locales`。
- 插件专用前端依赖写入 `web/package.json`。`frontend/pnpm-workspace.yaml` 的 `packages` 须包含 `../plugins/*/web`。在 `frontend/` 用 `pnpm --filter ../plugins/announcement/web --fail-if-no-match install --no-frozen-lockfile --ignore-scripts` 安装，检查共享锁文件差异。

## 从 GitHub 安装

完成 `catch:install` 后，在项目根目录用 `go run . catch:plugin:install owner/repo@v1.0.0 --dry-run --json` 预览可信来源。预览会联网，省略版本会选最高稳定标签。首次预览的 `data.requires` 只列出静态可读的依赖。已锁定插件的预览显示编译后的实际依赖。

核对提交、目录、前端依赖和目标数据库，正式安装沿用已核对的明确 Tag。安装会执行第三方 Go 代码，依次运行直接和间接依赖（含已启用插件）及目标插件的待处理迁移，再启用所需插件。仅在授权范围内执行。

安装中断时保留本地改动，先查 `issues[]`。来源或版本解析、下载、插件包读取失败时，报告没有 `data.status`。存在该字段时再按状态核对安装进度。

- `rollback_failed`、`source_conflict` 或 `local_changes` 时暂停重试，核对报告中的文件、注册入口、源码摘要和锁记录，避免覆盖现场。
- `restored` 表示本次写入已回滚，锁文件中可能没有该插件。修复加载或依赖问题后，用此前核对过的仓库和 Tag 重新预览。
- `incomplete` 时核对 `plugins.lock`、前端依赖、迁移记录和实际表结构，修复后用锁定的仓库和 Tag 重试。成功后重载常驻服务，含页面的插件还需重新构建前端。

## 核对依赖

在宿主根目录运行 `go doc go.catchadmin.com/catchadmin/plugin.Manifest` 核对实际 API。按需填写依赖。此例使用 Admin 登录，并直接导入 `golang.org/x/mod/modfile`。

```go
Dependencies: plugin.Dependencies{
    Plugins: map[string]string{"admin": "^1.0.0"},
    Backend: map[string]string{"golang.org/x/mod": "v0.42.0"},
},
```

- 保留已有 `Requires`。注册时与 `Dependencies.Plugins` 按 ID 合并，两处同名约束去掉首尾空白后必须相同。宿主决定 Core 版本，新入口省略 `Manifest.Core`。
- 没有额外模块时省略 `Backend`。填写时在 `Entry()` 中直接返回或用 `:=` 声明局部变量再返回，用字面量列出所有直接导入的第三方模块和精确版本，覆盖测试与条件编译，排除标准库、插件、Core 和 Laravel。遇到 `invalid_backend_dependency`，先核对实际导入、模块路径和两份 `go.mod`。
- 首次安装预览从 `Entry()` 的字面量读取插件 ID 和版本约束，忽略后续动态改写。正式安装和重试由编译后的 Catalog 校验插件依赖。`Backend` 必须在整理 Go 模块前确定，编译后还要逐项一致。`catch:inspect` 中的 `requires` 是注册后的约束映射。后台 `GET /admin/plugins` 的 `dependencies` 仍为 ID 数组，版本详情可从 `dependency_details` 读取。

## 按需注册能力

目录名、包名和 `Manifest.ID` 保持一致。`Manifest` 声明版本、直接依赖、菜单和权限。用具名字段初始化 `plugin.Definition`，保留 `Operations: operations()` 和插件根目录的 `operations.go`，逐项注册数据库迁移。

- 路由回调接收 `*routing.Router`，路径相对后台前缀。校验清单和挂载路由时都会调用它，函数内只注册路由。
- 提供认证或授权中间件的插件在 `Definition.MiddlewareContracts` 登记实例与用途。对路由上每个已登记的认证或授权中间件，`catch:check` 按名称查找提供者。本插件自行提供即可，否则在 `Manifest.Requires` 或 `Manifest.Dependencies.Plugins` 直接声明至少一个对应提供者。使用 Admin 的中间件时声明 `admin`，无需重复登记。跨插件引用权限键还要直接依赖权限所有者。
- 插件语言包用 `//go:embed lang/*.json` 嵌入，注册 `Locales`。新增 CRUD 资源前核对中英文文件与嵌入声明。新增语言还需在 `laravel.Options.Translations` 注册。
- 在 `Listeners` 中注册类型化监听器。事务内普通事件用 `plugin.Listen`，提交后检查插件状态。确需分发时执行才用 `plugin.ListenAtDispatch`。
- System 监听 `events.Notify`。用事务上下文调用 `event.Dispatch`，按收件人和业务事件设置去重 `Key`，只传允许展示的内容。通知失败不应成为判断业务成功的依据。用 `go list -m -f '{{.Dir}}' go.catchadmin.com/catchadmin` 定位模块，查看其 `docs/10-notifications.md`。
- 通过 `Manifest.Settings` 注册设置页的组件和排序，插件自行实现读取、保存、校验和授权。仅注册页签无需依赖 `system`。要把按钮挂到系统配置页面，直接依赖 `system`，在 `Manifest.PermissionMenus` 将本插件的权限键映射到 `SystemSetting`。参见 `plugins/monitor/plugin.go` 和 `catchadmin-permission`。
- 定时业务按固定周期或可配置计划选读 `catchadmin-schedule`。

## 排查启停

查看插件管理接口 `GET /admin/plugins`（默认前缀）的 `data[].restriction.code`。仅在需要变更状态且目标环境明确时执行启停命令。

- `missing_dependencies` 或 `active_dependents` 时，按 `restriction.plugins` 核对直接和间接依赖的启用记录。
- `setup` 时检查 `BeforeEnable` 对参数的要求。用 `go run . catch:plugin:enable <id> [setup]` 启用，省略参数传入空字符串。停用后再启用会再次调用该钩子。
- `permanent` 表示该插件启用后无法停用。

## 验收

重新编译应用，用 `go run . catch:inspect --plugin=announcement --json` 和 `go run . catch:check --plugin=announcement --json` 核对依赖、路由和菜单。启用插件、同步菜单、授予角色权限是独立的环境操作。页面缺失时还要检查前端构建。
