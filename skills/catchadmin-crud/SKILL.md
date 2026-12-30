---
name: catchadmin-crud
description: 在 CatchAdmin 插件中生成或修改业务资源，处理模型字段、迁移、分页筛选、关联、树和批量写入。
---

# 开发业务资源

标准插件骨架可用生成器。先检查现有模型、入口、路由和迁移，已有资源直接修改业务源码。定制入口按相邻资源接入，保留已有注册方式。

## 核对生成器与入口

使用与宿主编译时相同的 Core 生成代码。入口保留 `entry := plugin.Entry{...}`、`Plugin: plugin.Definition{Operations: operations(), Locales: locales}` 和 `return entry`。首次生成资源会在返回前插入 `registerResources(&entry)` 和资源注册调用。

- 新模板同时检查 `Manifest.Dependencies.Plugins` 与 `Manifest.Requires`。只有两处都未声明 `admin` 时才补 `^1.0.0`。默认值写入 `Dependencies.Plugins`。
- 为旧插件追加资源前，检查 `resources.go` 和 `tests/plugin_test.go`。旧测试可能只根据 `Requires` 注册 Admin。改用新约束时同步核对两处判断，保留原约束和其他依赖。
- 入口测试会注册 Admin 测试桩。CRUD 测试使用真实 Admin，先验证访客 401 和普通账号 403，再提权并重新登录。需要其他插件时补齐注册和启用顺序。旧模板和手写改动都可能触发 `file_conflict`。核对差异，保留业务代码。

## 生成新资源

生成器要求分页，不接受 `features.pagination: false`、`features.import: true` 或 `features.export: true`。XLSX 动作按 `catchadmin-excel` 单独接入。生成器不接受 `admin` 作为目标插件，新增 Admin 资源时沿用相邻资源的源码结构。以下以已注册的公告插件为例，在项目根目录设置 `APP_ENV=local` 或 `APP_ENV=testing` 后预览。

```sh
core_dir=$(go list -m -f '{{.Dir}}' go.catchadmin.com/catchadmin)
go run . catch:make:crud announcement Item --spec="$core_dir/docs/announcement.json" --dry-run --json
```

- 按业务调整插件 ID、资源名和规格。需要定制时将示例复制到项目中的新文件并修改 `--spec` 路径，保留 Go 模块缓存原样。
- `readable: false` 的字段不能开启搜索或设置 `list: true`。`writable: false` 的字段不能指定表单控件、设置 `required: true` 或 `createOnly: true`。服务端赋值的归属字段不能从普通表单透传。
- `createOnly: true` 仅允许创建时写入。资源至少保留一个更新时可写的字段。`search: "like"` 仅适用于 `string` 和 `text`。
- `features.deletedAt` 默认关闭。开启只预留可空列和内部字段，生成的删除仍是物理删除。软删除需单独实现记录保留和查询、写入范围。
- 检查 `files` 和 `issues`，确认后去掉 `--dry-run`。生成器会向插件共享的 `operations.go` 追加契约。注册后用 `go run . catch:gen:types --plugin=announcement --json` 生成类型，再检查页面。已发布表结构通过新迁移演进。
- 生成或修改资源后，逐项核对 `Manifest.Menus` 中的菜单和动作标题，以及 `Manifest.PermissionTitles` 中的独立动作标题。在插件的 `lang/zh-CN.json` 和 `lang/en.json` 中用相同的 `navigation.*` 键维护中英文译文。中文值须与声明的默认标题完全一致，前端按该值查找翻译。

## 修改字段和查询

用 `go run . catch:inspect --route=announcement.items.index --related --json` 定位候选调用方。按实际代码查列表、选项、导出、表单和其他插件。查模型用 `--model=Item --plugin=announcement`，查表用 `--table=announcement_items`。仅 `data.table.status=present` 表示读到了真实表结构。

1. 创建和编辑的字段及语义都相同时才共用表单，否则按动作定义类型。普通表单用 `r.Validate[T]()`，依赖当前记录 ID 时预填私有字段再用 `ValidateInto`。保留 `DeletedAt` 的 `json:"-"`。唯一性校验及接口契约变化查 `catchadmin-api`。
2. 区分省略、零值和 `null`。生成的更新表单对可选字符串使用 `validation.Sometimes[*string]`。省略字段会保留原值，显式传 `null` 会写入空字符串。按 `catchadmin-frontend` 检查编辑时主动清空字段的请求体和保存后回显。
3. 固定筛选用 `r.Query[T]()` 读取，分页结构嵌入 `api.PageParams`。`Page()` 将小于 1 的 `current` 设为 1，`size=0` 时取 20，负数原样保留。调用前校验 `size`，生成模板对负数和超过 100 的值返回 HTTP 422。自定义接口按实际限制校验。
4. 用 `q.Scope(f.Apply)` 复用条件。字面包含搜索用 `q.WhereContains("name", keyword)`，直接传入原始关键词。多字段搜索用 `WhereGroup` 包住整组条件，后续字段通过 `OrWhereGroup` 内的 `WhereContains` 追加。动态排序和筛选用 `resource.Paginate` 及字段白名单。
5. 在数据库分页前完成授权范围和筛选，排序末尾加唯一键。用 `api.Page(q.Paginate(db.Writer(r), f.Page()))` 返回。按需要预加载关联，避免逐行查询。
6. 列表、选项和导出可共用基础查询，各自限定动作权限、字段投影和分页。选项使用独立路由，按实际动作声明权限。新增 XLSX 任务或修改影响已有导出的筛选时查 `catchadmin-excel`。

## 树与批量写入

- 对使用整数 `id/parent_id` 且根父键为 0 的模型，移动节点时用 `tree.CheckAncestors` 检查缺失父级和环，事务与锁由调用方负责。用完整、已授权且排好序的节点调用 `tree.Build`，先解决缺失父级，避免用单页数据组树。
- 用 `resource.Table` 时，`Update` 和 `Delete` 按主键去重。更新或删除的目标缺失或写入前已超出范围时返回 404。配置了行范围时，创建或更新后复查越界会回滚并返回 403。`AfterWrite` 返回错误时主表写入可能已保留，关联操作需要原子性时用外层事务并传递事务上下文。按上面的 `go list` 命令定位模块后，查看 `$core_dir/docs/06-table-resources.md`。

## 验收

用 HTTP 和持久化结果验证正常输入、非法字段、无权对象和部分失败。筛选使用相似记录检查误匹配和分页总数，验证选项及导出内容。树覆盖自指、移动到子节点和缺父节点。批量写入覆盖重复 ID、混合可见范围和失败后的原值。
