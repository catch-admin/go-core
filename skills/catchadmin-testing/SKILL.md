---
name: catchadmin-testing
description: 为 CatchAdmin 插件变更选择回归用例、运行跨模块验证，解读 catch:check 报告与升级差异。
---

# 验证业务变更

先核对项目的 `go.mod`、`plugins/go.mod`、当前生效的 `go.work` 和前端包脚本。根目录 `go test ./...` 不会自动递归其他 Go 模块。按修改范围找最终断言所在的包，跨插件的任务、下载和通知可能由不同插件负责。

静态检查核对声明。HTTP 测试覆盖必填、缺省、零值、null、越权、空列表、分页外层、业务失败和 422。核对创建与更新的差异、动态对象和禁止返回的字段。用生成类型检查前端调用，用原始快照审查公开契约变化。

`catch:check --verify` 检查宿主、共享的 `plugins/go.mod` 和后台 `frontend/`。Core 在自己的模块目录中单独测试。核对 `skipped` 的原因。

## 插件依赖回归

用 `catch:inspect --plugin=<id> --json` 核对 `requires` 是否包含全部直接依赖。支持 `Manifest.Dependencies` 时，覆盖只用 `Requires`、只用 `Plugins`、两者合并和同名约束冲突。用 `catch:check` 验证 `Backend` 版本，包含测试和条件编译的导入。格式 1 快照比较插件约束，Go 模块精确版本另查两份 `go.mod`。

用当前模板测试插件补注册、重跑同一资源、追加第二个资源和保留手写改动。检查 `tests/plugin_test.go` 与 `tests/resource_<name>_test.go`，确认无权限请求发生在授予超管权限之前。

## 多语言错误回归

对同一条失败请求分别省略语言头、使用 `client.WithHeader("Accept-Language", "en-US")` 和不支持的语言。核对本地化文案、动态参数以及应用的默认语言和回退语言。测试时也要通过 `laravel.Options.Translations` 注册参与语言协商的文件。直接通过 HTTP 断言，错误对象的 `Error()` 可能只返回翻译键。

- 业务限制保持 HTTP 200 和 `code=400`，指定状态的错误保持原 HTTP 状态。
- 字段错误返回 422，核对 `msg` 为第一条提示、`data.<字段>.0` 为对应译文，多字段错误均保留。普通 422 可返回 `data=null`。
- 切换语言后检查没有残留翻译键、未替换的占位符或泄露的内部错误。异步任务使用实际执行上下文，单独核对持久化文案。

## 选择检查

从项目根目录执行，运行开发命令时设置 `APP_ENV=local` 或 `APP_ENV=testing`。将示例中的 `admin` 换成实际插件 ID。按改动选择检查，避免重复执行已覆盖的步骤。

| 场景 | 命令与范围 |
| --- | --- |
| 装配与静态契约 | `go run . catch:check --plugin=admin --json`，核对权限映射、菜单和路由。实际角色行为用 HTTP 断言 |
| 单插件 | 从宿主根目录执行 `go -C plugins test -count=1 ./admin/...` |
| 跨插件 | 在共享模块用 `go -C plugins test -count=1 ./...`。岗位查询在 Admin，导出断言在 System。共享登录日志筛选时两边的类型和测试都要检查 |
| 应用启动与插件注册 | `go test ./...` 和 `go vet ./...`，插件模块另测 |
| 标准 Vue 后台 | `pnpm --dir frontend run test:access`、`pnpm --dir frontend run lint`、`pnpm --dir frontend run build`，按角色验证交互 |
| 发布前检查 | 用同一范围的基准快照执行 `go run . catch:check:upgrade --from=releases/v1.json --json`，将路径替换为实际快照文件。用 `go list -m -f '{{.Dir}}' go.catchadmin.com/catchadmin` 定位模块，查阅其 `docs/11-dev-commands.md` 中的「快照与升级检查」 |

综合验证先用 `go run . catch:check --verify --dry-run --json` 查看计划。预览跳过数据库查询和外部测试、构建。在可信测试环境去掉 `--dry-run` 执行。加 `--plugin=admin` 时仍会编译应用和构建后台，但 Go 测试和 vet 限于 Admin，跳过项目根模块的测试、其他插件测试、前端测试和 Lint。

核对 `data.verification.status`、`data.verification.steps[]` 和顶层 `issues[]`。`planned` 仅表示预览，`partial` 也会返回退出码 0。

- `skipped` 步骤查 `reason`。内建检查失败或有警告时可能同时没有 `command` 和 `reason`，从顶层 `issues[]` 查原因和建议。例如 `api_types_stale` 需按 `catchadmin-api` 核对生成类型与实际接口。
- 有 `command` 时可在对应的 `dir` 下单独复跑。修正问题后按原范围重新执行验证。`go_test` 的 `tests` 和 `skipped_tests` 只统计顶层测试，子测试的结果查 `go test -json` 输出。

## 业务断言

优先复用 `plugins/internal/plugintest` 中的应用和账号夹具。`plugintest.New` 默认加载 Admin 和 System，可传入额外的插件入口。需要自定义插件组合时，用 `testapp.New` 配合 `catchadmin.ServiceProvider(...)` 声明插件及其依赖。使用隔离测试库和临时磁盘，核对数据库连接与建库权限。通过测试夹具创建业务数据。

查询、迁移和事务改动分别用 SQLite、MySQL、PostgreSQL 验证。SQLite 普通测试使用 `DATABASE_URL=sqlite::memory:`，需要多个连接或子进程共享数据的 Core 测试使用 `testapp.SharedDatabase`。MySQL 和 PostgreSQL 使用独立测试库，账号需有建库权限。涉及 Redis 的用例设置独立的 `LARAVEL_TEST_REDIS_URL`。按需用 `go test -race` 验证并发写入和锁。

```go
const path = "/admin/announcement/items"
guest.GetJSON(path).AssertUnauthorized()
member.GetJSON(path).AssertForbidden()
reader.GetJSON(path).AssertOK().AssertJSONPath("code", 200).
    AssertJSONPath("total", 1).AssertJSONMissingPath("data.0.deleted_at")
```

上例假设使用默认前缀，来源 IP 允许访问，插件已启用，三个客户端分别为访客、无权用户和仅能读取一条记录的用户。按实际角色和数据改写。

- 写入要同时断言 HTTP 状态、业务码和持久化结果。用非法字段、越界对象和部分失败验证负面路径。迁移变动覆盖新装和既有版本升级，涉及驱动差异时分别验证目标数据库。
- 新增筛选要检查共享查询、下拉和导出。异步任务分别验证入队、执行、下载者、文件内容与执行前撤权。调度业务直接测试处理函数与时间边界。
- 用 `go test -json -count=1` 定向执行时确认目标测试确实运行。交付时分别记录通过、失败、跳过、零命中和环境缺失，并给出失败用例与复现命令。
