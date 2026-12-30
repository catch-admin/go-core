---
name: catchadmin-api
description: 声明 CatchAdmin 路由的 Operation，排查 unknown_operation、请求校验与错误翻译，生成或修复跨插件 OpenAPI 和 TypeScript 契约。
---

# 从 HTTP 行为同步接口契约

从项目根目录运行开发命令，设置 `APP_ENV=local` 或 `APP_ENV=testing`。以下用岗位列表举例，替换成目标路由和插件。

```sh
go run . catch:inspect --route=permission.positions.index --related --json
```

找到注册路由的插件、Handler、请求结构、实际返回值和调用方。`--related` 只提供静态候选。路由前缀、类型所属包和操作所属插件可能不同。

## 请求、响应与错误

- 用 `r.Query[T]()` 读查询。可选参数绑定失败可能回退到默认值，需要返回 422 时单独校验。普通表单用 `r.Validate[T]()`，在 `handlers/requests/` 的 `Rules()` 中用 `validation.For` 组织规则。
- 编辑校验依赖当前记录时，把路由解析并授权的 ID 写入表单私有字段，再用 `r.WithContext(db.Writer(r)).ValidateInto(&form)`。例如岗位编码用 `model.Unique[models.Position]().Ignore(in.id)` 排除自身。验证保留原编码成功、改用其他岗位编码返回 422 且原值未变。
- 明确新增和编辑的可写字段。测试缺省、零值和 `null` 各自的持久化结果。`request:"optional"`、`request:"nullable"` 只影响生成的请求契约，运行时行为仍由绑定和校验决定。
- 具名错误放在 `<id>err/errors.go`。`api.BusinessError` 对应 HTTP 200 和业务码 400，`api.NewError` 指定 HTTP 状态，`api.FieldError` 绑定字段。Handler 返回 `api.Fail(err)`，直接传字符串会原样展示。
- 在插件 `lang/zh-CN.json` 和 `lang/en.json` 中写相同的相对键和占位符。例如 `item.limit` 含 `:max`，Go 用 `api.BusinessError("announcement.item.limit", "max", max)`。字段名用 `Label`，专用校验提示用 `rule.Message`。通过 `Accept-Language` 验证 422 的 `msg` 和 `data` 字段路径。

调用其他插件的中间件或权限键时，先在 `Manifest.Dependencies.Plugins` 或旧版 `Manifest.Requires` 中声明对应提供方。修改插件管理接口时保留 `dependencies` 的字符串数组形状，`dependency_details` 为可选分组对象。

## 声明 Operation

插件入口注册 `Operations: operations()`。在插件根目录 `operations.go` 按完整路由名关联 Handler 的真实类型，保留已有公开 `Name`。`Query`、`Body` 和 `Response` 使用类型示例。

| 实际成功响应 | Operation |
| --- | --- |
| `api.OK(row)` 或固定组合 | `Response` 用对应的行或投影结构体 |
| `api.Page(...)` | `Response` 用单行类型，设 `Page: true`，保留顶层 `current/size/total` |
| 无分页选项 | `Response` 用切片，空结果验证为 `[]` |
| `api.OK(nil)` | 省略 `Response` |
| 下载文件 | `Download` 填媒体类型，省略 `Page` 和 `Response` |

多分支路由为各分支指定唯一 `Name`，用 `When` 表达实际路径或查询条件，默认分支省略 `When`。它只描述契约。遇到 `unknown_operation` 时按 `issues[].route` 补齐声明，验证每个实际分支。

## 生成和验收

查找所有引用变更类型的 `operations.go`。例如 Admin 和 System 都使用 `LoginLogFilters`。按路由从 `catch:inspect` 的 `operations[].query.properties` 核对筛选字段，与同名响应字段分开检查。对每个受影响插件预览，核对 `files`、`issues` 和未声明的路由。

```sh
go run . catch:gen:types --plugin=admin --dry-run --json
go run . catch:gen:api --plugin=admin --dry-run --json
```

预览时核对文件动作、统计和诊断。去掉 `--dry-run` 更新所需产物，全量生成时才省略 `--plugin`。检查 `web/types/api.generated.ts` 的差异、调用方和 HTTP 结果，再次预览应为 `unchanged`。禁止手改生成文件。

发布前按相同范围比较快照。移除菜单或改变菜单完整路径、组件会触发警告。另行核对 `Operation.Name`、其他菜单属性、权限标题、权限与菜单的映射及设置页。

用 `go list -m -f '{{.Dir}}' go.catchadmin.com/catchadmin` 定位模块。接口声明与生成规则见该目录的 `docs/12-openapi.md`，快照的错误、警告和未检查项见 `docs/11-dev-commands.md` 的「快照与升级检查」。
