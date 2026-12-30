# CatchAdmin 开发命令

从项目根目录运行 `laravel catch:…` 或 `go run . catch:…`。[应用启动](../catchadmin.go)时仅在 `APP_ENV=local` 或 `APP_ENV=testing` 注册本章的开发命令。其中 `catch:plugin:install` 会执行迁移并启用插件。

## 从 GitHub 安装插件

在已经完成 `catch:install` 的项目中运行。将示例中的 `zhangsan/article@v1.0.0` 换成可信的公开仓库和实际 Tag。预览、正式安装和重试都使用同一个 Tag。**正式安装会直接执行第三方 Go 代码并修改当前数据库，不会再询问确认。** 先核对仓库、版本和目标环境。

```sh
laravel catch:plugin:install zhangsan/article@v1.0.0 --dry-run --json
laravel catch:plugin:install zhangsan/article@v1.0.0
```

每次省略版本时，命令都会重新选择符合 SemVer 的最高稳定 Tag。显式指定时须填写完整 Tag 名，也可指定预发布版本。命令下载该 Tag 指向的提交。预览会访问 GitHub，在临时目录中解析依赖，按需访问 Go 模块代理。预览列出目标目录、注册文件和依赖变更，不加载新插件、不写入项目、不执行数据库操作。

作者将单个插件目录作为仓库根目录，保留 `plugin.go`、`operations.go` 和其他源码，推送与 `Manifest.Version` 对应的 Tag，版本比较时允许前缀 `v`。无需 Release、插件描述文件或额外的打包流程。插件共用 `plugins/go.mod`，发布目录中不要放独立的 Go 模块、工作区、依赖目录或符号链接。仓库名可以与插件 ID 不同，两个入口文件的包名和 `Manifest.ID` 必须一致。

首次安装按以下顺序执行。

1. 检查插件目录、注册 ID 和来源是否冲突。在项目的临时副本中加入插件源码和入口，依次在 `plugins/` 和项目根目录执行 `go mod tidy`。声明了 `Manifest.Dependencies.Backend` 时先固定精确版本，验证实际导入的模块归属。省略时由 Go 解析缺失模块的初次版本。若需更改已有依赖版本或 Go 版本，命令停止并报告冲突。
2. 依赖解析成功后，将源码写入 `plugins/<id>/`，更新 `plugins/plugins.go` 和所需的模块文件。项目根目录的 `plugins.lock` 记录仓库、Tag、提交和源码摘要，建议与插件源码和依赖文件一同纳入版本控制。
3. 安装器通过一次 `go run` 加载新入口。缺失或不兼容的插件依赖会阻止安装，请先安装所需插件。
4. 如果插件含有 `web/package.json`，安装器在 `frontend/` 中按目录筛选目标插件并安装依赖，更新共享锁文件。工作区的 `packages` 需包含 `../plugins/*/web`。预览报告 `data.frontend` 和可选的 `data.frontend_dependencies`，不会执行 pnpm。正式安装禁用安装脚本。前端安装失败时保留源码和注册，暂停迁移和启用，修复后用相同版本重试。
5. 按依赖顺序执行所有直接和间接依赖的待处理迁移，再执行目标插件的迁移。已启用的依赖也会检查，项目本身和无关插件的迁移保持原状。在一个事务中按依赖顺序启用停用的插件和目标插件，沿用 `catch:plugin:enable` 的空初始化参数和菜单同步事件。重载常驻服务，含页面的插件需重新构建并发布前端。

**失败恢复**　加载失败会恢复本次修改的文件，遇到并发修改则保留现场并报告。进入数据库阶段后保留源码和已完成的迁移，启用失败会回滚本次启用事务。MySQL 的 DDL 可能局部生效，重试前请核对迁移记录和表结构。

**重试**　已有锁定记录时，使用 `plugins.lock` 中的仓库和 Tag。同一插件 ID 对应的仓库、Tag、提交或下载源码的摘要与锁定记录不同会报 `source_conflict`。本地插件的源码摘要与锁定记录不符，或入口未注册，会报 `local_changes`。首次加载和锁定重试均核对插件版本，并逐项比对 `Backend` 的模块路径和版本。插件依赖由编译后的 Catalog 校验，锁定版本的预览也使用该结果。校验通过后，安装器复用已注册的插件，继续安装前端依赖、执行待处理迁移并启用插件。

`--json` 的 `data` 提供 `id`、`repository`、`tag`、`commit`、`sha256`、`requires`、`added_modules`、`frontend`、`migrations_started`、`enabled` 和 `status`。`frontend` 表示插件是否包含 `web/package.json`。首次安装预览只检查 `Entry()` 直接返回或通过 `:=` 声明后返回的清单。生成 CRUD 时的注册调用不会跳过已声明的插件版本检查。动态追加的依赖以实际加载为准。请在返回的清单中直接填写 `Dependencies.Backend` 字面量。迁移列表包含已开始执行的项目，失败时请结合 `issues` 和 `migrate:status` 核对结果。

首次预览的 `data.dependencies` 只包含静态可读的约束和模块版本。正式加载和锁定重试成功后，`requires` 和 `dependencies.plugins` 返回实际插件 ID 和生效的版本约束。`catch:inspect` 保留 `title` 和有效的 `requires` 映射，按声明输出 `dependencies`。两条命令的 `frontend_dependencies` 来自 `web/package.json` 的运行时依赖，省略本地路径和仓库地址。模块检查以关闭 go.work 后的宿主和插件模块为准。正式加载及重试时还会根据可用的构建信息核对已链接模块，若声明的模块被替换或版本不符则停止。本地工作区另有替换时，可用 `go list -m all` 复核实际构建版本。

### 手动安装插件的前端依赖

本地开发或排查 `frontend_install_failed` 时，从项目根目录进入 `frontend/`，再按插件目录安装。将 `article` 换成插件 ID。

```sh
cd frontend
pnpm --filter ../plugins/article/web --fail-if-no-match install --no-frozen-lockfile --ignore-scripts
```

命令会更新 `frontend/pnpm-lock.yaml`。如果之前自动安装失败，回到项目根目录，按 `plugins.lock` 中的仓库和 Tag 重新运行 `laravel catch:plugin:install zhangsan/article@v1.0.0`，继续迁移和启用。

## Agent 开发环境

在项目根目录先预览再安装。

```sh
laravel catch:agent:init --dry-run --json
laravel catch:agent:init --json
```

`catch:agent:init` 使用编译时嵌入的[官方 Skills](../skills/)，只安装或更新 `.agents/skills/<名称>/SKILL.md`，不修改 `AGENTS.md`。运行时无需联网，也不要求项目包含业务插件或前端工程。

### 按任务使用 Skills

| 任务 | Skill |
| --- | --- |
| 创建、安装和装配插件，核对依赖，接入事件、通知与设置页 | [catchadmin-plugin](../skills/catchadmin-plugin/SKILL.md) |
| 生成资源、核对 CRUD 模板、修改字段、共享查询、树与批量写入 | [catchadmin-crud](../skills/catchadmin-crud/SKILL.md) |
| 请求与响应、错误翻译、OpenAPI 和跨插件类型生成 | [catchadmin-api](../skills/catchadmin-api/SKILL.md) |
| Vue 页面、路由、组件、表单与流式请求 | [catchadmin-frontend](../skills/catchadmin-frontend/SKILL.md) |
| 菜单同步、角色授权、行与字段权限 | [catchadmin-permission](../skills/catchadmin-permission/SKILL.md) |
| XLSX 模板、导入导出、异步任务与纠错文件 | [catchadmin-excel](../skills/catchadmin-excel/SKILL.md) |
| 上传、文件库选择、附件关联、授权预览与下载 | [catchadmin-file](../skills/catchadmin-file/SKILL.md) |
| 字典选项、业务字段校验和已保存值回显 | [catchadmin-dictionary](../skills/catchadmin-dictionary/SKILL.md) |
| 固定调度、后台动态计划、执行记录与防重叠 | [catchadmin-schedule](../skills/catchadmin-schedule/SKILL.md) |
| 按影响范围选择测试、验证接口契约、比较发布快照 | [catchadmin-testing](../skills/catchadmin-testing/SKILL.md) |

### 更新和团队定制

更新依赖后，重新编译应用并再次预览、安装。报告中的 `data.core` 取自 `plugin.ContractVersion`。文件内容相同会显示 `unchanged`。

- 每个 Skill 从 YAML 文件头开始，官方内容以 `<!-- catchadmin:end sha256=… -->` 收尾。团队补充说明写在标记之后，更新时会保留。
- 命令只更新校验通过的官方内容，其他目录和文件保持原样。
- 同名自建 Skill、官方内容被修改或标记损坏会报告 `file_conflict` 并阻止整批写入。先保留差异。将自建 Skill 调整为独立名称，或把改动移到标记之后并从版本管理中恢复上次安装的官方内容及标记，再预览核对。

### 使用已安装的 Skills

在项目根目录打开新会话。若工具未自动发现 Skills，可在任务中直接指定对应的 `.agents/skills/<名称>/SKILL.md`。

例如给列表加搜索，用 `catchadmin-crud` 查共享筛选，用 `catchadmin-frontend` 核对搜索框和分页。若改动同时影响导出，再用 `catchadmin-excel` 验证文件内容。

业务项目可用 `go list -m -f '{{.Dir}}' go.catchadmin.com/catchadmin` 定位当前版本的 `skills/` 和 `docs/`。技能中的 System 文件中心、字典和后台计划示例依赖相应的插件或服务，使用前先确认它们已启用。

维护 Skills 时，除安装测试外，按[行为回归用例](../tests/devtools/skills_eval.md)核对技能选择和实际产物。

## Agent 使用流程

先看项目中已有的实现，尽量把查询限定到当前路由。

```sh
laravel catch:inspect --route=permission.positions.index --json
laravel catch:inspect --plugin=monitor --json
laravel catch:check --json
```

创建前先选好插件 ID。它同时用作目录名、Go 包名和注册标识，在同一项目中必须唯一。计划公开发布时，建议加上作者或品牌前缀，例如将 `article` 命名为 `jackarticle`，降低与其他插件重名的概率。内部插件可以直接用 `article`。

从零创建公告插件时，用 [公告配置](announcement.json) 生成一个带搜索、独立详情权限和 Vue 表单的后台资源。示例预留 `deleted_at` 列，删除操作仍会永久删除记录。以下示例使用标准插件布局和 `frontend/` 工程。示例会在当前项目添加业务插件，试用时在临时工作副本执行。

```sh
core_dir=$(go list -m -f '{{.Dir}}' go.catchadmin.com/catchadmin)
laravel catch:make:plugin announcement --title=公告管理 --register --dry-run --json
laravel catch:make:plugin announcement --title=公告管理 --register --json
laravel catch:make:crud announcement Item --spec="$core_dir/docs/announcement.json" --dry-run --json
laravel catch:make:crud announcement Item --spec="$core_dir/docs/announcement.json" --json
# 重新编译已注册新资源的应用，首次前端类型检查前先生成类型
go run . catch:gen:types --plugin=announcement --json
laravel catch:inspect --route=announcement.items.index --json
laravel catch:check --plugin=announcement --json
go -C plugins test ./announcement/...
laravel catch:gen:api --plugin=announcement --json
(cd frontend && pnpm install --frozen-lockfile && pnpm exec vue-tsc --noEmit && pnpm build)
```

`catch:make:plugin` 在插件根目录创建 `plugin.go` 和 `operations.go`。`Entry()` 通过 `Operations: operations()` 关联两者。`catch:make:crud` 把每个资源的五条契约追加到同一个 `operations.go`，`resource_<资源>.go` 只负责菜单和权限。保留 `operations()` 直接返回 `[]plugin.Operation{...}` 的写法和完整路由名字符串，以便安全追加。遇到同名契约冲突时先检查差异。

新插件同时生成 `<id>err/errors.go`、`lang/zh-CN.json` 和 `lang/en.json`，入口通过 `//go:embed lang/*.json` 和 `Locales: locales` 注册语言文件。语言文件中写 `record.not_found`，错误包中使用 `<id>.record.not_found`。例如公告插件可调用 `api.Fail(announcementerr.RecordNotFound)` 返回 404。详见[多语言错误处理](04-http-access.md)。`core` 是保留的语言命名空间。

新增 CRUD 资源时，保持 `plugin.go` 的[标准入口结构](../internal/devtools/generator/templates/plugin/entry.tmpl)。`Entry()` 的第一条语句创建只含 `Manifest` 和 `Plugin` 的 `entry`，其中 `Plugin` 使用 `plugin.Definition{Operations: operations(), Locales: locales}`。中间只调用以 `register` 开头的注册函数，最后 `return entry`。自定义入口触发 `registration_conflict` 时，保留已有逻辑，手工接入资源。

调整注册或业务类型后，先重新编译应用和单独构建的 CLI。Vue 模板从插件的 `web/types/api.generated.ts` 引用 `Operations`。首次使用时按生成报告中的 `data.next` 生成类型。添加多个资源后，可按插件一次生成类型。同名重跑时，手写内容与生成结果冲突会阻止整批写入。

发布前可按[快照与升级检查](#快照与升级检查)比对两个版本的插件声明。

### 读懂结果

命令默认无交互。`--help` 查看参数。`--json` 在 stdout 输出一个对象，请勿与 `--quiet` 同用。`command` 和 `dry_run` 标识操作，`data` 是命令特有的结果。示例为插件生成预览，省略 `--register` 时只写插件目录。

```json
{
  "command": "catch:make:plugin",
  "dry_run": true,
  "files": [
    {"path": "plugins/article/README.md", "action": "create"},
    {"path": "plugins/article/articleerr/errors.go", "action": "create"},
    {"path": "plugins/article/lang/en.json", "action": "create"},
    {"path": "plugins/article/lang/zh-CN.json", "action": "create"},
    {"path": "plugins/article/operations.go", "action": "create"},
    {"path": "plugins/article/plugin.go", "action": "create"},
    {"path": "plugins/article/tests/plugin_test.go", "action": "create"}
  ],
  "issues": [
    {
      "level": "warning",
      "code": "plugin_id_hint",
      "path": "plugins/article/plugin.go",
      "message": "Plugin ID \"article\" also names the directory and Go package. For public plugins, consider an author or brand prefix (e.g. jackarticle) to avoid naming conflicts."
    }
  ]
}
```

- `plugin_id_hint` 是命名建议，仅在预览新建或实际新建 `plugin.go` 时出现。命令仍按指定 ID 执行。遇到 `plugin_id_taken` 或 `file_conflict` 时，先检查已有插件和文件。
- 退出码 `0` 表示命令成功。`issues` 中的 `warning` 仍值得核查。退出码 `1` 表示执行失败或检查发现错误，`2` 表示 Laravel 参数解析失败。应用编译、启动及参数解析失败可能发生在命令开始前，此时读 stderr。`go run` 可能将程序的非零退出码转换成 1。
- 预览用 `create/update`，成功写入用 `created/updated`。内容相同返回 `unchanged`。发现 `conflict` 时整批不写。生成预览不会在项目中创建目标文件或目录。插件安装预览会创建临时目录，并在退出时清理。
- Agent 按 `issues[].code` 分支，结合 `path` 和 `message` 定位。例如 `file_conflict` 要先读差异，`registration_conflict` 要检查 `plugins/plugins.go` 或插件入口，`invalid_spec` 要修正输入。`write_failed` 时按 `files` 确认已经写入的路径。文件逐个写入，未提供跨文件事务。
- Agent 修改过的源码留给后续直接编辑。若重跑与已存在的内容冲突，保留业务改动。带生成标记的 OpenAPI 和 TypeScript 产物允许重新生成。官方 Skills 按上面的区段校验规则更新。发布快照另取新文件名。

## 命令参考

| 命令 | 行为 |
| --- | --- |
| `catch:agent:init [--dry-run] [--json]` | 在当前项目安装或更新官方 Skills，保留团队自定义内容 |
| `catch:plugin:install owner/repo[@tag] [--dry-run] [--json]` | [从 GitHub 安装插件](#从-github-安装插件)，自动注册、迁移并启用 |
| `catch:inspect [--plugin=id] [--route=name] [--related]` | 列出已编入应用的插件、依赖、菜单、路由、Handler 文件及行号、接口类型。按路由过滤时只保留相关菜单。加 `--related` 追踪调用方。用 `laravel route:list --json --middleware` 查看路由挂载后的中间件 |
| `catch:inspect --model=Name`、`--table=name` 或 `--component=Name` | 查模型字段和关联、数据库结构或 Vue 组件及用例。可加 `--plugin=id` 限定源码范围 |
| `catch:inspect --api=resource.Paginate` | 从当前项目使用的 `go.catchadmin.com/catchadmin` 模块读取公开签名、注释、示例和调用位置 |
| `catch:make:plugin <id> [--title=标题] [--register]` | 生成 `plugin.go`、`operations.go`、错误包、中英文语言文件、README 和入口测试。ID 遵循[插件目录约定](https://github.com/catch-admin/go/blob/main/plugins/README.md)。`--register` 在 `plugins/plugins.go` 的 `All()` 返回的 `[]plugin.Entry` 字面量中追加入口并补齐导入。自定义注册方式请省略 `--register` 并手动添加入口。下次编译生效 |
| `catch:make:crud <id> <Resource> [--spec=file]` | 在生成器创建的插件内增加一个资源。自动补齐 Admin 依赖、迁移、模型、请求、五个动作及其 Operation、菜单、权限、Vue、请求函数和 HTTP 测试。省略配置时使用标题和状态。自定义入口或动态装配需按已有约定手工接入 |
| `catch:check [--plugin=id]` | 核对 Admin 中间件顺序、依赖、权限键、接口声明与菜单和设置组件。应用启动并注册插件时，[Catalog](../plugin/catalog.go) 会先校验清单 |
| `catch:check [--plugin=id] --verify [--dry-run]` | 增加按钮权限、生成类型、模型与迁移状态检查，执行 Go 验证和前端脚本。加 `--dry-run` 可先看执行计划 |
| `catch:gen:api [--plugin=id] [--output=file]` | 按 [OpenAPI 生成规范](12-openapi.md) 导出 3.1.0 文档，默认写 `docs/api/openapi.json`，指定插件时写 `docs/api/<id>.json` |
| `catch:gen:types [--plugin=id]` | 为每个插件生成 `plugins/<id>/web/types/api.generated.ts`。`Operations` 按完整路由名索引参数和成功响应，包含 [CatchAdmin 响应外层](04-http-access.md) |
| `catch:snapshot [--plugin=id] [--output=file]` | 默认返回契约数据，指定 `--output` 时将快照写入独立 JSON 文件 |
| `catch:check:upgrade --from=file [--plugin=id]` | 只读比对基准快照与当前程序，见[快照与升级检查](#快照与升级检查) |

### 快照与升级检查

在基准版本保存快照，在待检查的版本读取同一份文件。两个版本须分别加载各自的插件和路由。

```sh
# 基准版本
laravel catch:snapshot --output=releases/v1.json --json

# 待检查版本
laravel catch:check:upgrade --from=releases/v1.json --json
```

`--from` 也可读取 `catch:snapshot --json` 重定向保存的报告。[快照读取器](../internal/devtools/contract/snapshot.go)要求快照的 `format` 为 `1`，`core` 非空且包含 `plugins`。快照结构中出现未定义字段会报 `invalid_snapshot`。指定 `--plugin` 时，基准中必须包含该插件，否则报 `missing_baseline`。

[比较逻辑](../internal/devtools/contract/upgrade.go)按基准中的插件 ID、路由名和接口分支的 `When` 匹配。以下情况会报错。

- 基准插件被移除或版本降低。升级检查忽略已弃用的 `Manifest.Core`。格式 1 快照保留顶层 `core`，并按合并后的 `requires` 比较插件约束。
- 插件新增依赖，或基准中收录的依赖插件版本不满足当前约束。
- 已声明的权限键、迁移、路由或接口分支被移除。已注册迁移的文件 SHA-256 发生变化。
- 路由的方法、URI、域名、中间件顺序或内容、推导出的权限键发生变化。
- 查询、请求体或响应的字段被移除或类型改变，输入增加必填项，响应必填项变为可选，或分页标记、请求及响应媒体类型改变。仅新增可选输入字段不会报错。

以下情况会给出警告。

| 警告 | 触发条件 |
| --- | --- |
| `menu_changed` | 按菜单名匹配，基准中的菜单被移除，或其完整路径、组件改变 |
| `dependency_changed` | 已有依赖的约束改变，且未触发版本不满足的错误。基准未收录该依赖插件时，无法核对其版本 |
| `migration_unverified` | 迁移名含路径、无法读取 `plugins/<id>/database/migrations/<name>.go`，或任一侧缺少可比较的摘要 |

检查不会单独报告新增插件、路由、接口分支、权限键、菜单或迁移，也不会单独报告移除依赖。它不比较 `Operation.Name`、`PermissionTitles`、`PermissionMenus`、`Settings` 和菜单的其他属性。发布前另行核对生成类型、数据库迁移执行情况与实际角色授权。

### 按名称查实现

从项目根目录执行。`--route`、`--model`、`--table`、`--component`、`--api` 每次选一个，`--related` 仅配合 `--route` 使用。参数冲突时返回 `invalid_filter`。

```sh
laravel catch:inspect --route=permission.positions.index --related --json
laravel catch:inspect --plugin=admin --model=Position --json
laravel catch:inspect --table=admin_positions --json
laravel catch:inspect --component=AdminTablePanel --json
```

| 查询结果 | 如何使用 |
| --- | --- |
| `data.plugins[].routes[].related` | 从 `requests` 和 `models` 找请求与模型。`helpers[].other_callers` 列出复用同包函数的其他入口。沿 `api`、`callers` 和 `tests` 找前端调用和候选测试。例如修改岗位分页时，还要核对下拉选项和导出 |
| `data.models[]` | 按 Go 类型名查 `models/`。`fields` 区分列、JSON 名和关联。`table_source` 为 `TableName` 表示显式表名，`convention` 表示按框架约定推导，`dynamic` 表示源码无法确定 |
| `data.table` | 按 snake_case 表名查默认连接的列、索引、外键。`models` 和 `migrations` 单独列出源码声明。迁移定位支持 `schema.Create`、`schema.Alter` 的字面量表名 |
| `data.components[]` | 在`frontend/`和插件 `web/` 的 `components/` 内按组件名或短横线名称匹配。`declarations` 指向 props、事件、插槽等声明，`usages` 指向使用该组件的 Vue 文件和行号 |

只有 `--table` 读取数据库元数据，命令不查询业务行。`status=present` 表示已读取结构，`missing` 表示当前库缺表，`unavailable` 表示无法读取元数据。后两种情况下有源码声明时保留结果并报告警告，无声明时返回错误。指定 `--plugin` 后，表需要在该插件的模型或迁移中有匹配声明。

源码来自项目和已注册插件，路径相对项目根目录，行号从 1 开始。同名结果全部返回。`--plugin` 限定路由归属，`--related` 仍跨插件查找调用方。`basis=static_candidates` 表示静态匹配，按路径核实后再修改。命令只跟进一层同包辅助函数，前端按常见请求方法、路径和导入语句匹配。动态拼接、二次封装和自定义别名可能遗漏。空数组不能证明没有调用方。

### 查询 Core 公共 API

```sh
laravel catch:inspect --api=resource --json
laravel catch:inspect --api=resource.Paginate --json
laravel catch:inspect --api=resource.Table.Detail --json
laravel catch:inspect --api=excel --plugin=admin --json
laravel catch:inspect --api=access --json
```

`--api=core` 查根包，其他名称指向 Core 的直接子包。类型名会带出其公开方法。命令从项目根目录执行 `go list -find`，按工作区、模块缓存或 `replace` 定位已安装源码，关闭依赖下载。`api_unavailable` 时检查项目能否用 Go 在本地解析对应导入路径，`unknown_api` 时先查询整个包核对符号名。

- `data.api.import_path` 为 Go 导入路径。`core` 为当前程序的 Core 契约版本。`module_version` 只在 Go 能提供模块版本时出现。使用本地目录替换模块时，该字段可能省略。
- `catch:snapshot` 的顶层 `core` 和生成的 OpenAPI `info.version` 取自 `plugin.ContractVersion`。查询实际安装的模块版本可运行 `go list -m go.catchadmin.com/catchadmin`。
- `symbols[]` 给出名称、种类、签名、注释和声明位置。`examples` 从该版本 `docs/` 的 Go 片段提取，最多 3 条。声明和示例路径相对 Core 模块目录。
- `usage_count` 和 `usages` 来自项目常用 Go 目录和已注册插件，路径相对项目根目录，最多显示每个符号的前 5 处引用。`--plugin` 仅筛选使用位置。静态匹配支持包别名以及 `resource.Contains.LikePattern` 等直接引用，局部变量上的方法调用可能遗漏。

### 验证插件改动

```sh
laravel catch:check --plugin=admin --verify --dry-run --json
laravel catch:check --plugin=admin --verify --json
```

普通 `catch:check` 检查装配与契约。若插件的 TS 或 Vue 文件通过相对路径显式导入或重新导出自身的 `web/types/api.generated.ts`，缺失时会报 `api_types_missing`，并给出对应插件的生成命令。预览会检查静态声明和已有生成类型，列出待执行的步骤，跳过数据库查询和外部测试、构建。正式验证只在可信项目中执行。项目测试可能创建隔离测试库，构建脚本可能写入产物或自动生成的声明文件。验证命令不会自动安装依赖、执行数据库迁移或覆盖 API 类型。

| 步骤 | 范围 |
| --- | --- |
| `contracts`、`permissions` | 普通检查及插件 Vue、TS 文件中 `hasAction('权限键')` 的字面量。插件没有 `web/` 目录时，`permissions` 标记为 `skipped`。动态权限和实际授权仍需业务测试 |
| `api_types` | 使用与 `catch:gen:types` 相同的逻辑，在内存中比对已有的 `web/types/api.generated.ts`。文件缺失且检查器识别到本插件对它的导入或重新导出时，报 `api_types_missing`。文件缺失且未识别到引用时跳过。手写类型需另行核对 |
| `database` | 只读检查所选插件注册的迁移是否待运行，核对默认库中的表、模型列是否存在。动态表名、列类型转换、索引和数据内容需另查 |
| `go_build`、`go_vet`、`go_test` | 编译应用，针对选中插件运行静态检查与测试。省略 `--plugin` 时检查应用和 `plugins/go.mod` 对应的插件模块。缺少插件模块时报告跳过。Core 在其仓库中单独验证。测试计数按顶层测试统计 |
| 前端 | 后台只检查 `frontend/package.json`。页面在 `frontend/src/views/` 或 `plugins/<id>/web/pages/` 中查找。运行声明的 `typecheck`、`type-check` 或 `types:check` 和 `build`。构建内已有 `vue-tsc --noEmit` 时可合并为一步。省略 `--plugin` 时，构建后还会执行已声明的 `test:access` 和 `lint`，分别记录为 `frontend_test` 和 `frontend_lint` |

读取 `data.verification.status` 和 `steps[]`。`planned` 表示预览，`passed` 表示检查通过，`partial` 表示存在警告或跳过项，`failed` 表示发现错误并返回退出码 1。`partial` 的退出码为 0，需检查各步的 `reason`、`skipped_tests` 和顶层 `issues`，不能据此认定所有项目都已通过。

外部命令逐项运行，单项超时为 10 分钟。失败后继续独立检查。报告只保留定位信息，按 `issues[].code`、`path`、`line`、`column` 和 `suggestion` 排查。需要完整日志时，在步骤的 `dir` 下重跑 `command` 数组中的命令。例如 `model_column_missing` 应先比对模型的 `db` 标签、连接和迁移，`api_types_stale` 应先预览 `catch:gen:types` 并核对接口变化。

### CRUD 配置

首次生成资源会在 `plugin.go` 的 `return entry` 前调用 `registerResources(&entry)`。它在 `resources.go` 注册路由和迁移，检查 `Manifest.Requires` 与 `Manifest.Dependencies.Plugins`，两处都缺少 `admin` 时才补 `^1.0.0`。默认约束写入 `Dependencies.Plugins`。

同一模板生成的文件内容一致时，重跑不会重复写入。已有文件与模板不一致会触发 `file_conflict`，包括旧模板生成的文件。先核对差异和手写改动，并按[测试指南](07-testing.md#验证生成的插件)检查入口和资源测试。

资源名用单数 PascalCase，字段和表名用 snake_case，路由段用 kebab-case。`name` 若填写必须与命令一致。当前使用分页，Excel 操作按 [Excel 任务](09-tasks.md) 单独实现。配置只在生成时读取。

`features.deletedAt` 默认关闭。设为 `true` 时，迁移会创建可空时间列 `deleted_at`，模型会增加不参与 JSON 序列化的 `DeletedAt *time.Time` 字段。生成的 CRUD 仍执行物理删除，列表、详情和更新均不会自动按该列过滤记录。

[生成器](../internal/devtools/generator/crud.go)在插件的 `database/migrations/` 目录按文件名排序查找第一个以 `_create_<表名>.go` 结尾的迁移文件，找到后复用文件名。没有匹配文件时按执行时间生成 `YYYY_MM_DD_HHMMSS_create_<表名>.go`。文件名匹配不查询数据库。

| 字段选项 | 取值 |
| --- | --- |
| `name`、`type` | 必填。支持 `string`、`text`、`int`、`boolean` |
| `label`、`length`、`required` | 显示文案、文本长度和必填标记。`string` 默认长度 255 |
| `readable`、`writable`、`list` | 分别控制接口可见、表单可写和列表显示，默认开启。`readable: false` 时禁止设置 `list: true` 或启用搜索。`writable: false` 时禁止设置 `required: true`、指定表单控件或设置 `createOnly: true` |
| `createOnly` | 默认 `false`。设为 `true` 时仅创建可写。资源至少保留一个更新时可写的字段 |
| `search` | `eq` 精确匹配，`like` 仅适用于 `string` 和 `text`，不区分大小写地匹配子串，`%` 和 `_` 按普通字符处理。省略时不生成筛选 |
| `form` | `string` 和 `text` 可选 `input`、`textarea`。`int` 可选 `number`、`switch`，开关值为 1 和 2。`boolean` 使用 `switch`，值为 `true` 和 `false` |

例如新建客户时填写一次来源，后续编辑保留该值。可将下列内容保存为 `client.json`，执行 `go run . catch:make:crud announcement Client --spec=client.json --json`。

```json
{"fields":[
  {"name":"name","type":"string","required":true},
  {"name":"source","type":"string","createOnly":true,"required":true},
  {"name":"note","type":"text","readable":false},
  {"name":"count","type":"int","writable":false},
  {"name":"active","type":"boolean"}
]}
```

同字段共用 Form。设置 createOnly 时生成 StoreClient 和 UpdateClient，创建类型嵌入更新字段。编辑时隐藏创建专用项，只提交可编辑字段。TS 更新函数还会拒绝带有 source 的变量。只读字段留给服务端赋值。

- 可选只写字段不回填。编辑其他字段时，表单省略未经操作的 note，后端通过 `validation.Sometimes[*string]` 区分缺省与清空。提交新值会替换，显式提交 null 或空串会清空。只在创建时收集的信息可同时设为 createOnly。
- 可选整数开关创建时默认 1，更新时省略保留现值。显式提交只能为 1 或 2。
- 新生成的可选编辑字段使用 [Sometimes](12-openapi.md)。编辑时省略保留原值，显式传入 `0` 或 `false` 会更新。已有手写或已生成的资源需要单独核对，重新生成类型不会改动其业务代码。

生成测试依赖独立测试库，见[测试命令](07-testing.md)。生成的 CRUD 使用动作权限。涉及部门、租户或字段权限时，继续按[表资源](06-table-resources.md) 限定数据范围，并补充跨主体测试。

## 接口类型如何生成

为 Handler 注册命名路由，在插件根目录的 `operations.go` 中引用实际输入和输出。用 `laravel catch:inspect --route=permission.positions.store --json` 查看结果。OpenAPI、TypeScript、检查和快照共用这份声明。字段语义、分支响应和 `unknown_operation` 排查见 [OpenAPI 生成规范](12-openapi.md)。

显式使用 `Permission{Action: ...}` 时，让路由和 `Definition.PermissionActions` 共用覆盖映射。提供认证或授权中间件的插件还要在 `Definition.MiddlewareContracts` 登记用途。Laravel 的路由信息只保留中间件名称，检查器按插件登记的中间件契约识别用途。`handler_authorization` 提示 Handler 中直接出现的授权调用，间接授权、实际角色和行级策略需用 HTTP 测试确认。

## 开发命令的实现

[命令入口](../internal/devtools/commands.go) 负责注册、解析参数和分发命令。修改命令时，按职责查看对应的包。

| 命令 | 实现 |
| --- | --- |
| `catch:make:plugin`、`catch:make:crud` | [generator](../internal/devtools/generator/) 生成模板文件、更新注册代码 |
| `catch:plugin:install` | [plugininstall](../internal/devtools/plugininstall/) 下载插件、处理依赖、执行安装和恢复 |
| `catch:inspect` | [inspect](../internal/devtools/inspect/) 查找路由、模型、组件和调用位置 |
| `catch:check` | [verify](../internal/devtools/verify/) 检查权限、类型和表结构，执行验证计划 |
| `catch:gen:api`、`catch:gen:types`、`catch:snapshot`、`catch:check:upgrade` | [contract](../internal/devtools/contract/) 解析路由契约、生成文档和类型、比较快照 |
| `catch:agent:init` | [agent.go](../internal/devtools/agent.go) 安装或更新官方 Skills |

各命令共用 [project](../internal/devtools/project/) 读取项目和 Go 源码，用 [report](../internal/devtools/report/) 记录诊断信息与文件变更。在 `go-core/` 目录执行 `go test ./internal/devtools/... ./tests/devtools` 同时运行包内测试与命令回归测试。数据库配置见[测试指南](07-testing.md)。
