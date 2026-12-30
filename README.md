<p align="center">
  <img src="docs/images/logo.png" width="84" alt="CatchAdmin">
</p>
<h1 align="center">CatchAdmin Core</h1>
<p align="center">为 Laravel for Go 应用提供插件注册、生命周期管理和后台开发工具。</p>
<p align="center">
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.27-007D9C" alt="Go 1.27"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Laravel_for_Go-v0.5.0-C34242" alt="Laravel for Go v0.5.0"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-3156A5" alt="Apache 2.0"></a>
</p>
<p align="center">
  <a href="https://github.com/catch-admin/go">完整后台</a> · <a href="#接入应用">接入应用</a> · <a href="#管理插件">管理插件</a> · <a href="docs/README.md">开发文档</a>
</p>

[CatchAdmin Go](https://github.com/catch-admin/go) 提供登录、权限和 Vue 后台页面。在 Laravel for Go 项目中，通过 `go.catchadmin.com/catchadmin` 的 `ServiceProvider` 注册所需插件。

## 核心能力

| 能力 | 可以解决的问题 |
| --- | --- |
| [插件清单](docs/02-plugins.md) | 在启动时检查依赖是否缺失、版本是否兼容，以及路由名、菜单路径和权限键是否冲突 |
| [生命周期](docs/03-lifecycle.md) | 按依赖顺序注册插件，管理启停状态，控制路由、命令、事件监听器和任务的执行 |
| [数据访问](docs/06-table-resources.md) | 按当前主体限定可访问的记录和字段，处理分页、批量写入与树形数据 |
| [Excel](docs/08-excel.md) · [异步任务](docs/09-tasks.md) | 从结构体定义生成 XLSX 模板，处理导入、导出与队列任务 |
| [接口契约](docs/12-openapi.md) | 从命名路由和 Go 类型生成 OpenAPI 3.1 文档及 TypeScript 类型 |
| [开发工具](docs/11-dev-commands.md) | 生成插件与 CRUD 资源，检查契约，对比升级前后的接口、权限和迁移 |

## 工作原理

```mermaid
flowchart LR
    Entries["应用提供 plugin.Entry"] --> Provider["ServiceProvider"]
    Provider --> Catalog["Catalog 校验与排序"]
    Catalog --> Register["向 Laravel 注册插件能力"]
    Catalog --> Runtime["应用级 Runtime"]
    State[("插件启用记录")] --> Runtime
    Runtime --> Check["执行时检查插件和依赖状态"]
```

**注册**发生在应用启动时。每个 [plugin.Entry](plugin/definition.go) 由两部分组成。`Manifest` 声明插件 ID、版本、依赖、菜单和权限。`Plugin` 字段中的 `plugin.Definition` 提供路由、迁移、命令和任务等实现。

**启用**决定哪些功能可以运行。`catchadmin.From(ctx).Catalog()` 可查询已注册的插件，`catchadmin.From(ctx).List(ctx)` 可查询启用状态和启停限制。停用后，插件路由返回 404，后续任务会跳过该插件的业务回调。用 `migrate` 统一执行已注册的数据库迁移。

## 接入应用

使用 Go 1.27 和 [go.mod](go.mod) 对应版本的 Laravel for Go。CatchAdmin Go 已包含以下依赖和注册代码。需要手动接入时，在项目的模块根目录运行以下命令。

```sh
go get go.catchadmin.com/catchadmin@latest
go list -m go.catchadmin.com/catchadmin
```

需要固定版本时，将 `@latest` 换成目标模块标签。`go list -m` 用于查看 Go 模块版本。宿主选择 Core 模块版本。`Manifest.Core` 已弃用。插件可沿用 `Requires`，或使用 [`Manifest.Dependencies`](docs/02-plugins.md) 声明插件和 Go 模块依赖。

在 `bootstrap/app.go` 中引入以下三个包。这里使用[骨架中的本地模块 `plugins`](https://github.com/catch-admin/go/blob/main/plugins/plugins.go)，其 `All()` 返回 `[]plugin.Entry`。自建应用请使用自己的清单包路径。

```go
import (
    "go.catchadmin.com/catchadmin"
    laravel "go.laravel.com"
    "plugins"
)
```

将以下注册项合入现有的 `laravel.Options.Packages`，保留应用的其他包。

```go
Packages: []laravel.Package{
    catchadmin.ServiceProvider(plugins.All()...),
},
```

`ServiceProvider` 接收插件清单，注册路由、命令和调度任务等。完整示例见[应用入口](https://github.com/catch-admin/go/blob/main/bootstrap/app.go)和[注册实现](register.go)。

## 首次安装

使用内置 Admin 插件的全新项目可直接运行 `go run .`，打开 [本机安装页](http://127.0.0.1:8000/install)，从应用配置开始。向导可检查 SQLite 文件或测试 MySQL、PostgreSQL 连接、生成配置、初始化插件并创建超级管理员。安装页随 Core 提供，打开页面无需 Node.js。已有配置的项目继续走常规启动流程。详见[网页初始化](docs/03-lifecycle.md#网页初始化)。

在项目根目录执行 `laravel catch:install`，按提示生成配置并执行迁移。首次安装按依赖顺序启用所有已注册插件。重跑时仅补齐常驻插件及其依赖。本地交互安装默认启动开发服务。只安装不启动时追加 `--no-dev`，只初始化后端时追加 `--skip-frontend`。详见[后台初始化](docs/03-lifecycle.md#后台初始化)。

## 管理插件

在开发或测试环境中，用 `laravel catch:plugin:install owner/repo@v1.0.0 --dry-run` 预览[公开 GitHub 插件](docs/11-dev-commands.md#从-github-安装插件)。去掉 `--dry-run` 后会直接执行第三方代码，补齐 Go 依赖，注册、迁移并启用插件及其已安装的依赖。请先确认来源和数据库。

手动管理插件时，先配置数据库，再从项目根目录执行迁移并检查插件列表。

```sh
go run . migrate
go run . catch:plugin:list
```

以骨架内置插件为例，System 依赖 Admin，Monitor 同时依赖两者。下面的命令按依赖顺序启用它们。

```sh
go run . catch:plugin:enable admin
go run . catch:plugin:enable system
go run . catch:plugin:enable monitor
```

用 `go run . catch:plugin:disable monitor` 停用监控。标记为 `Permanent` 的插件启用后无法停用。直接或间接依赖目标插件的其他插件只要仍有启用记录，就会阻止停用。详见[插件启停](docs/03-lifecycle.md)。

## 开发第一个插件

在 [CatchAdmin Go](https://github.com/catch-admin/go) 的 `local` 或 `testing` 环境运行。下面的示例使用模块自带的[公告配置](docs/announcement.json)，生成公告管理插件及带搜索、表单和详情权限的资源。命令会写入插件目录并更新注册清单，请在新的工作副本中执行。最后一条命令运行生成的 CRUD 集成测试。先按[测试指南](docs/07-testing.md)配置测试专用的 `DATABASE_URL`，测试账号需有建库权限。

```sh
go run . catch:make:plugin announcement --title=公告管理 --register --json
core_dir=$(go list -m -f '{{.Dir}}' go.catchadmin.com/catchadmin)
go run . catch:make:crud announcement Item --spec="$core_dir/docs/announcement.json" --json
go run . catch:gen:types --plugin=announcement --json
go -C plugins test ./announcement/...
```

前两条生成命令支持 `--dry-run` 预览。生成后，在项目根目录执行 `go run . migrate` 和 `go run . catch:plugin:enable announcement`，重启 Go 与 Vite 开发服务器。更多选项见[开发命令](docs/11-dev-commands.md)。

## 开发与测试

以下命令在 **`go-core/` 目录**执行。插件契约和 Excel 读写测试都可以脱离数据库运行。

```sh
GOWORK=off go build -mod=readonly ./...
GOWORK=off go test ./tests/plugin ./tests/excel
```

集成测试支持 `DATABASE_URL=sqlite::memory:`。使用 PostgreSQL 或 MySQL 时，测试账号需要建库权限。参见[测试指南](docs/07-testing.md)。

[文档索引](docs/README.md) · [HTTP 与授权](docs/04-http-access.md) · [模型列表](docs/05-model-lists.md) · [站内通知](docs/10-notifications.md) · [提交问题](https://github.com/catch-admin/go-core/issues)

## 许可证

CatchAdmin Core 采用 [Apache 2.0 许可证](LICENSE)。
