# 表资源 · resource.Table

`Table.Paginate(ctx, query)` 返回一页可见记录。

| 入口 | 契约 |
| --- | --- |
| `TableName`、`Key`、`Fields` | 主键为整数，默认 `id`，只读。字段 map 的键是公开名，`Column` 映射物理列。 |
| `Scope`、`Narrow` | 分别构造同一操作的行范围，按主键取交集。`resource.ForSubject` 从请求上下文读取主体，缺少主体时返回 401。插件应在对应路由组挂载写入主体的认证中间件。 |
| `AllowField` | 按主体和操作收紧 `Read/Write`。禁读字段从输出中省略，显式请求或写入未授权字段返回 403。筛选和排序还须字段可读且开放对应操作。 |
| `Paginate / Detail / Export` | 分别返回 `*pagination.Paginator[db.Values]`、单条 `db.Values`、全量 `[]db.Values`。详情缺失或越界返回 404。 |
| `Create / Update` | 未设置行范围时，单条记录直接写入。设置了 `Scope` 或 `Narrow` 时，写入后在同一事务内复查新建或更新的记录。若写入后的记录超出范围，整笔事务回滚并返回 403。 |
| `Update / Delete` | 更新和删除按主键去重，在写入语句中限定目标行范围。目标不存在或写入前已超出范围时，受影响行数少于目标数，返回 404。多个目标在同一事务中处理，失败时整批回滚。 |
| `AfterWrite(ctx, op, ids)` | 主表写入和范围校验成功后，用调用方的 `ctx` 同步执行一次。回调返回错误时，主表写入保留，错误返回给调用方。创建还会返回已生成的主键。 |
| `tree.Build(rows, root, id, parent)` | 传入完整且已授权的行及顶层父键。保留同级顺序。重复键、节点占用根键、缺父节点、环均返回错误。 |
| `tree.CheckAncestors[T](ctx, id, parent, missing, cycle)` | 模型使用整数列 `id` 和 `parent_id`，根节点的父键为 0。新增时（`id == 0`）只检查直接父级，移动时沿父级逐层检查。缺失或成环时返回调用方传入的对应错误。事务和加锁由调用方负责。 |

如果行范围依赖关联记录，关联必须在范围校验时已经存在。调用方自行开启事务时，由调用方决定是否回滚。

[字段与权限](../resource/fields.go) · [查询](../resource/query.go) · [行读取与类型转换](../resource/rows.go) · [表写入](../resource/batch.go) · [树](../tree/tree.go) · [写入与行权限用例](../tests/resource/resource_test.go) · [跨驱动列类型用例](../tests/resource/columns_test.go)
