# 后台站内通知使用指南

**异步 Excel 导入、导出已自动通知任务提交人。** 其他业务在需要提醒的地方派发一次 [`events.Notify`](../events/notify.go) 即可。所有类型共用 System 的[监听器](https://github.com/catch-admin/go/blob/main/plugins/system/listeners/notify.go)和 `admin_notifications` 表，无需逐个注册。

## 1. 启用通知

[System](https://github.com/catch-admin/go/blob/main/plugins/system/plugin.go) 注册通知监听器、收件箱接口和通知表迁移。首次运行 [`catch:install`](03-lifecycle.md#后台初始化) 会按依赖顺序启用已注册的插件，包括 Admin 和 System。

已安装的项目先确认 Admin 和 System 已启用。如有待执行的通知表迁移，在项目根目录运行 `go run . migrate`。部署新代码后重启后台服务和正在运行的队列 Worker，用 `go run . event:list` 检查监听器。

确认事件列表中有一条 `events.Notify`。站内信由 Laravel Go 在后台写入，无需额外启动通知队列。使用数据库队列的 [Excel 任务](09-tasks.md)仍需运行 `go run . queue:work`。

## 2. 在业务里发通知

例如，审批通过后提醒申请人。在原有业务文件中引入这三个包。

```go
import (
    "go.catchadmin.com/catchadmin/events"
    laravel "go.laravel.com"
    "go.laravel.com/event"
)
```

把下面这段放在审批结果保存成功后。`adminID` 是申请人的后台账号 ID，`requestID` 是申请单 ID。沿用当前请求、任务或事务的 `ctx`。

```go
if err := event.Dispatch(ctx, events.Notify{
    Type:    "approval.approved",
    To:      []int64{adminID},
    Title:   "采购申请已通过",
    Content: "可以查看审批结果了。",
    Data:    map[string]any{"request_id": requestID},
}); err != nil {
    laravel.Report(ctx, err)
}
```

在 HTTP Handler 中可以直接用 `r` 代替 `ctx`。在 `db.Transaction` 回调中传入该回调收到的事务上下文，提交后才会发送，回滚时丢弃通知。

| 字段 | 用法 |
| --- | --- |
| `Type` | 必填，最多 96 个字符。使用小写分段名称。首段是分类，例如 `approval.approved` 和 `approval.rejected` 都归入 `approval`。 |
| `To` | 后台账号 ID 列表。多人用 `[]int64{creatorID, reviewerID}`。同一账号只收一份，仅发送给已启用的账号。留空跳过站内信。 |
| `Title` | 必填，最多 128 个字符。 |
| `Content` | 可选，直接展示给收件人的文字摘要。 |
| `Data` | 可选，能编码为 JSON 的业务参数。只放收件人可以看到的内容，例如任务 ID。 |
| `Key` | 可选，最多 128 个字符。省略时每次都产生新通知。为同一收件人重复发送相同的非空键，会保留首条内容和已读状态。 |

**需要去重时**，在上面的结构体里加一行 `Key: fmt.Sprintf("approval:%d:approved", requestID),` 并引入 `fmt`。同一申请可以多次通过时，把审批轮次也放进键里。派发后保持 `To` 和 `Data` 不变，后台监听器可能仍在读取它们。

## 3. 验证 Excel 通知

点击后台右上角的铃铛，面板默认显示最近 5 条。切换「未读」只看未读消息，点「加载更多」查看更早的消息。[顶部导航栏](https://github.com/catch-admin/go/blob/main/frontend/src/components/core/layouts/admin-header/index.vue)在通知入口开启、用户已登录且有访问令牌、未锁屏、页面可见并且网络在线时，每 30 秒刷新未读数。打开面板时立即刷新。

点击消息正文标记该条已读。「全部已读」涵盖当前列表上界及之前的所有未读通知，包括尚未加载的消息。导出结果和纠错文件支持在通知里直接下载，下载失败保留原阅读状态。

用测试账号提交一次岗位导出，记下返回的 `data.task_id`。任务结束后，用同一账号查看通知。所有使用 [System 任务存储](https://github.com/catch-admin/go/blob/main/plugins/system/internal/tasks/store.go) 的异步工作表都走这条流程。

| 任务结果 | 收到的 `type` |
| --- | --- |
| 导出完成 | `excel.export.completed` |
| 导入完成，全部成功 | `excel.import.completed` |
| 导入完成，部分或全部行需纠正 | `excel.import.rejected` |
| 导入或导出执行失败 | `excel.import.failed` 或 `excel.export.failed` |

进度变化、重复完成回调、同步下载和模板下载不会产生通知。

登录后可通过 `GET /admin/excel-tasks/{id}/download` 下载本人已完成任务的导出结果或导入纠错文件。`permission.excel-tasks.download` 是[路由名](https://github.com/catch-admin/go/blob/main/plugins/system/routes/admin.go)，无需单独授予下载权限。撤销导出权限后，提交人仍可下载已有结果。未登录返回 401，访问他人任务、任务尚未完成或没有输出文件记录时返回 404。[下载条件](https://github.com/catch-admin/go/blob/main/plugins/system/handlers/excel_task.go) · [权限测试](https://github.com/catch-admin/go/blob/main/plugins/system/tests/excel_task_test.go)

## 4. 查询和标记已读

将测试账号登录返回的 `data.token` 放入环境变量 `ADMIN_TOKEN`。下例使用默认后台前缀 `/admin`，自定义前缀时调整 `inbox`。所有接口只操作当前账号的通知，超级管理员也遵循此范围。

```sh
inbox="http://localhost:8000/admin/user/notifications"
curl -fsS -H "Authorization: Bearer $ADMIN_TOKEN" "$inbox/summary?by_category=1"
curl -fsS -H "Authorization: Bearer $ADMIN_TOKEN" "$inbox?category=excel&unread=1&current=1&size=20"
```

摘要示例中有 3 条未读通知，最新通知 ID 为 108。省略 `by_category=1` 时只返回未读总数和最新 ID。

```json
{"code":200,"msg":"ok","data":{"unread_count":3,"latest_id":108,"by_category":{"excel":2,"approval":1}}}
```

列表按通知 ID 倒序返回，分页字段 `current`、`size`、`total` 在响应顶层。每页默认 20 条，最多 50 条。省略 `unread` 可同时看到已读和未读，省略 `category` 可查看所有分类。翻页时可加 `through_id=108` 固定本次浏览的上界。

例如，列表的 `data[0]` 可能是下面这条记录。

```json
{
  "id": 108,
  "type": "excel.export.completed",
  "title": "岗位导出完成",
  "content": "共导出 3 条记录",
  "data": {"task_id": 327},
  "read_at": null,
  "created_at": "2026-12-17T08:00:00Z"
}
```

**标记已读用通知 ID `108`，下载文件用任务 ID `327`。** 查询列表不会自动标为已读。`read_at` 为 `null` 表示未读。

| 操作 | 请求 | JSON 请求体 | 结果 |
| --- | --- | --- | --- |
| 单条已读 | `PUT /admin/user/notifications/108/read` | 无需请求体 | 返回该通知，重复操作保留首次阅读时间。访问他人的通知返回 404。 |
| 当前分类已读 | `PUT /admin/user/notifications/read` | `{"through_id":108,"category":"excel"}` | 仅标记 ID 小于等于 108 的 Excel 通知，返回 `data.updated` 实际更新数。 |
| 全部分类已读 | `PUT /admin/user/notifications/read` | `{"through_id":108}` | 标记本人所有分类中 ID 小于等于 108 的未读通知。 |

批量操作使用本次展示的最大通知 ID 作为 `through_id`。上界必须是正整数，缺失或无效时返回 422。空收件箱的 `latest_id` 为 0，跳过批量操作。

## 5. 没收到通知时

1. 查 `GET /admin/excel-tasks` 确认任务已结束。一直处于等待状态时检查 Excel Worker。
2. 确认查询账号是任务提交人或 `To` 中的启用账号。自定义业务还要检查是否重复使用了同一个 `Key`。
3. 检查迁移、监听器注册和应用日志。派发成功后，站内信可能还在写入。写入失败只上报，进程中断可能丢失提醒，业务结果以原记录为准。

站内信可通过顶部铃铛或上述接口验收。Webhook 尚未接入。
