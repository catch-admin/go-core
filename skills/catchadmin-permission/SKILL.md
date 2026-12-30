---
name: catchadmin-permission
description: 配置或排查 CatchAdmin 插件的菜单同步、角色与动作授权、角色层级、部门数据范围和字段权限。
---

# 核对权限边界

在项目根目录设置 `APP_ENV=local` 或 `APP_ENV=testing`，用 `go run . catch:inspect --route=announcement.items.index --json` 查询目标路由。分开记录提供插件、实际权限键、权限所有者和中间件。路由前缀不能确定归属。检查 Handler 及其调用的业务函数是否另有条件授权。

## 动作和菜单

本地化权限提示时保留原有 401、403 和用于隐藏资源存在性的 404。业务层需要专用提示时，在插件错误包用 `api.NewError(http.StatusForbidden, "announcement.publish_forbidden")` 定义具名错误，补齐中英文译文。不同语言下的拒绝结果和可见数据范围须一致。

- 使用 Admin 的动作授权时，在 `Manifest.Requires` 或 `Manifest.Dependencies.Plugins` 中直接声明 `admin`，先挂 `middleware.Authenticate{}`，再挂 `middleware.Permission{}`。自定义中间件由提供者在 `Definition.MiddlewareContracts` 登记用途，使用方直接依赖对应提供者。本插件自行提供时无需额外依赖。
- 默认权限键为完整路由名，在 `Manifest.Permissions` 声明。复用其他动作时让 `Permission{Action: key}` 和 `Definition.PermissionActions` 共用映射。跨插件使用权限键须直接依赖其所有者。核对 `catch:inspect` 和 OpenAPI 的权限键，再用访客、无权用户和仅具该权限的用户验证实际请求。选项与列表还要核对数据范围。
- System 执行异步 Excel 任务时按提交时的完整路由名复查权限，不应用 HTTP 权限映射。导入、导出路由名须与各自动作权限键一致。模板可复用导入权限，详见 `catchadmin-excel`。

登录后共享的接口保留 `middleware.Authenticate{}` 和必要的资源归属校验。即使路由名以 `permission.` 开头，也不要为这类接口声明角色动作或在前端用 `hasAction` 拦截。

- 在 `Manifest.Menus` 声明页面，用页面的 `Menu.Actions` 声明自带按钮。
- 独立按钮的权限键在本插件的 `Manifest.Permissions` 声明，标题可用 `Manifest.PermissionTitles` 指定。要挂到已有页面，用 `Manifest.PermissionMenus` 将权限键映射到页面的 `Menu.Name`。目标须有 `Component`，跨插件时须直接依赖页面所属插件。同一权限键不能再写入本插件的 `Menu.Actions`。
- Admin 将未指定页面的独立按钮放在根节点。指定页面只改变挂载位置，权限仍归声明它的插件所有。

核对当前管理员实际获得的菜单和动作。菜单可见、列表可读、详情可读、状态可改分别验证。修改权限键时，核对菜单节点、角色授权和调用方使用的键。

## 菜单不显示或角色授权不生效

先查看 `plugins/admin/README.md`，再用实际角色核对接口返回的菜单和动作。使用自定义授权时，按路由挂载的中间件追踪授权逻辑。

- 区分插件编入、启用、菜单同步和角色授权。启用补齐该插件声明的缺失节点。已启用插件新增节点后，`go run . permission:sync:menus` 会补齐所有已注册插件的缺失节点。执行前核对目标库和授权范围。同步保留已有标题、位置和排序，重新创建的节点需重新授权。
- 导航依赖获授权的目录和菜单 ID，按钮单独授权。保存 `permission_ids` 时包含全选与半选节点，核对父目录、页面和查看列表动作。只授予按钮不会生成导航。
- 更新角色时，省略 `permission_ids` 会保留授权，传 `[]` 会清空授权，传非空数组会替换授权。子角色提交的权限必须在直属上级已有权限内。移除的权限会从下级角色一并收回，新增权限不会自动下发。
- 变更 `parent_id` 时若省略 `permission_ids`，原授权仍会保留，即使超出新上级的权限范围。移动角色时核对新上级的权限，显式提交目标权限列表。更新后分别回读父子角色的权限，并用直接分配这些角色的账号验证。

## 行与字段

先查项目如何定义归属。跟随负责人当前部门和保存业务发生时部门，人员调岗后结果不同。仅在项目提供 Admin 的 `auth.VisibleAdmins` 且归属列保存管理员 ID 时，才使用下面的模型范围。

```go
scope, err := auth.VisibleAdmins(r, r.Route().Name)
if err != nil {
    return api.Fail(err)
}
q = scope.Apply(q, "owner_id")
```

- 上例的 `auth` 来自 `plugins/admin/auth`，假设路由名就是权限键。完成业务筛选后再套范围，避免随后追加顶层 OR。按实际授权动作逐项限定列表、详情、写入和导出。存在权限键覆盖时用有效权限键。
- 从受限查询取原记录，修改负责人时另查目标是否允许。需要原子性的写入在事务中锁定并重新核对。普通编辑表单不能顺带获得转移或启停权限。
- 动态字段访问用 `resource.Table`、`resource.ForSubject` 和 `AllowField`。明确可读、可写、筛选、排序与导出的字段。已恢复提交主体的后台任务可用 `access.Current(ctx)` 读取身份，按执行时授权取数。自动调度可能没有登录主体，按业务定义限定范围。

## 验收

将示例中的公告插件和路由替换为实际目标。运行 `go run . catch:check --plugin=announcement --json` 并用普通角色直接发请求。覆盖访客、缺少动作、本人、同部门、其他部门和撤权。检查越界详情、修改及删除的响应和数据库原值，敏感字段不能出现在无权读取的结果与文件里。给列表和导出设置不同范围，确认没有误用同一个动作。静态检查无法证明这些运行时行为。
