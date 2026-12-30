# 测试命令

插件测试和测试辅助代码统一放在 `plugins/<id>/tests/`。从项目根目录运行 `go -C plugins test ./admin/tests/...` 可验证后台管理插件及迁移。[插件目录约定](https://github.com/catch-admin/go/blob/main/plugins/README.md)

以下定向测试在 `go-core` 仓库根目录执行。

| 改动 | 命令 |
| --- | --- |
| 清单、依赖、贡献声明、命名路由与冲突 | `go test ./tests/plugin`（无需数据库） |
| 启停、依赖状态、跨连接可见性 | `go test -race ./tests/lifecycle` |
| HTTP、中间件、响应、插件装配 | `go test ./tests/feature` |
| 类型化模型列表 | `go test ./tests/resource -run TestPaginate` |
| 字段与行权限、批量写入、树 | `go test ./tests/resource` |
| Excel 模板、行转换、导入、导出 | `go test -race ./tests/excel`（无需数据库） |
| Excel HTTP 响应、异步任务、数据库队列 Worker | `go test -race ./tests/exceltask` |
| 开发命令、生成器和快照检查 | `go test ./tests/devtools` |

用 `APP_ENV=testing DATABASE_URL=sqlite::memory: go test ./...` 在本地运行 SQLite 测试。普通用例使用独立内存库。多连接或子进程需要共享数据时，用 `testapp.SharedDatabase` 启动临时文件库，测试结束后自动清理。SQLite 下 `b.JSON` 的实际列类型是 TEXT，动态资源表按文本读取它。

使用 PostgreSQL 或 MySQL 时，`RefreshDatabase` 创建独立测试库，账号需有建库权限。修改 SQL 或事务逻辑时，用三种驱动各跑一次。[测试应用](../tests/testapp/testapp.go)

## 验证生成的插件

从宿主根目录运行 `go -C plugins test ./announcement/... -count=1`。入口测试检查 Admin 依赖的两个声明来源。CRUD 测试先验证未登录的 401 和无权限的 403，再将测试账号设为超管、重新登录并验证写入。声明其他依赖时补齐测试注册，并先启用所需插件。

用当前模板生成插件并补注册，确认只更新注册清单。重跑同一资源应没有写入，追加资源后核对原始文件和迁移名。修改 `resources.go` 后再生成资源，应报告 `file_conflict` 并保留现有文件。

## 验证完整应用

在 `go-core` 仓库根目录运行以下命令。

```sh
go build -mod=readonly ./...
go vet ./...
go test -race -count=1 ./...
```

在 [CatchAdmin Go](https://github.com/catch-admin/go) 项目根目录配置测试数据库和 Redis，执行迁移并安装 Vue 后台依赖。`catch:check` 仅在 `local` 和 `testing` 环境注册。

```sh
APP_ENV=testing go run . catch:check --verify --json
```

该命令检查应用、业务插件和前端。检查 `data.verification.status`、`data.verification.steps` 和 `issues`。`partial` 也会返回退出码 0，需核对各步骤的 `reason` 和 `skipped_tests`。单独检查插件模块时使用 `go -C plugins test ./...`。[验证步骤](11-dev-commands.md#验证插件改动)
