# 模型列表

## 固定筛选条件

在筛选结构体中嵌入 [`api.PageParams`](../api/request.go)。`r.Query` 读取 `current` 和 `size`，`f.Page()` 将小于 1 的页码设为 1，条数为 0 时使用默认值 20。每页条数的范围由接口校验。

```go
type Filters struct {
    api.PageParams
    Published *bool `json:"published"`
}

func (f Filters) Apply(q *model.Builder[Announcement]) *model.Builder[Announcement] {
    if f.Published != nil {
        q = q.WhereEq("published", *f.Published)
    }
    return q
}
```

Handler 先限定可见记录，再用 `q.Scope(f.Apply)` 筛选。按主键或带主键的组合排序后，用 `api.Page(q.Paginate(db.Writer(r), f.Page()))` 返回分页结果。导出可复用同一个 Scope。

`catch:make:crud` 在至少一个字段配置了 `search` 时生成筛选结构的 `Apply` 方法。省略 `--spec` 时，默认配置为 `title` 和 `status` 启用筛选。筛选字段名 `page` 和 `page_params` 会与分页方法或嵌入字段重名，生成器会提示冲突。表单的 `Apply` 方法负责给模型赋值，生成条件与筛选无关。

## 动态筛选和排序 · resource.Paginate

```go
visible := model.Query[Announcement]().WhereEq("published", true)
page, err := resource.Paginate(ctx, visible, resource.Query{Current: 1, Size: 20})
```

| 契约 | 行为 |
| --- | --- |
| 行权限 | 调用方先限定可见行。客户端筛选作用于所有已有 OR 分支。涉及联合查询时，调用方先用子查询合并可见主键，用它约束外层模型查询，再把外层查询传给 `resource.Paginate`。 |
| 筛选与排序 | 模型可实现 `ListFields() map[string]resource.ListField`。键是客户端参数，`Column` 是物理列名，默认同键。`Filter` 开放指定匹配方式，`Sort: true` 开放排序。未开放的筛选或排序返回 422。 |
| 顺序 | 默认沿用传入查询的排序。显式 `Sort` 替换已有排序，`Desc` 控制方向。追加模型主键打破并列，支持嵌入字段提供的主键。 |
| 分页与输出 | `page.Items()` 为 `[]T`，保留 `With` 预加载。默认第 1 页、每页 20 条，上限 100。超出末页返回空数组并保留总数。 |
| 字段权限 | 响应遵循模型 JSON 标签，非空 `Query.Fields` 返回 422。按主体裁剪字段用[表资源](06-table-resources.md)。 |

[模型入口](../resource/model.go) · [筛选与分页实现](../resource/query.go) · [模型列表用例](../tests/resource/model_test.go)
