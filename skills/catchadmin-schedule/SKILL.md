---
name: catchadmin-schedule
description: 在 CatchAdmin 插件中注册固定周期任务或后台可配置的计划，排查调度、立即执行、重叠锁和执行记录。
---

# 注册定时业务

先在插件入口核对 `plugin.Definition`。按执行周期由代码指定还是由管理员配置来选择注册方式。将业务处理函数与调度注册分开，避免同一业务重复调度。

调度回调直接使用其他插件的服务时，在 `Manifest.Dependencies.Plugins` 或原有 `Manifest.Requires` 中声明对应插件。调度测试要覆盖依赖停用后的行为。第三方 Go 模块版本不参与插件启停。

## 固定周期

周期随代码发布时，用 `Definition.ScheduledCalls` 注册 `plugin.ScheduledCall`。设置唯一的 `Name`、`Run func(context.Context) error` 和 `Configure func(*schedule.Task)`。在 `Configure` 里指定频率，按执行时长与部署方式选择单节点运行和防重叠。从项目根目录运行 `go list -m -f '{{.Dir}}' go.catchadmin.com/catchadmin`，查看返回目录下的 `docs/02-plugins.md`。

核对业务时区和调度器时区。需要按本地自然日处理时，测试跨日边界。进程内短周期采样可查 `Definition.Ticks`，它的执行条件和生命周期与定时计划不同。

## 管理员配置周期

业务插件在 `Definition.ScheduleHandlers` 注册允许调用的本地键。示例放在 `plugin.Definition` 中，`closeExpired` 为本插件已有函数。

```go
ScheduleHandlers: map[string]plugin.TaskHandler{
    "close": {Title: "关闭过期订单", Run: closeExpired},
},
```

- `Run` 签名为 `func(context.Context, json.RawMessage) error`。例如插件 ID 为 `order`，后台选择 `order.close`。处理器自行解析并校验参数，自动调度可能没有登录主体，明确可处理的数据范围。考虑重试和幂等，避免在参数中保存凭证。
- 使用 System 管理计划时，先确认 System 和处理器所属插件已启用。处理器列表只包含已启用插件提供的处理器，保存和启用计划时会校验处理器是否可用。新建计划默认停用，需要自动调度时先显式启用。
- System 使用五段 UTC Cron，页面按浏览器本地时间展示记录。调度器启动时通过 `LoadScheduledTasks` 加载已启用计划的快照。修改、启用或停用计划后，重启所有常驻 `schedule:work` 进程以加载最新配置。重启前，已停用的计划仍可能按原周期执行。
- 自动和手动执行都检查计划提供者和处理器所属插件是否启用。具备立即执行权限的用户可以手动执行已停用的计划，无需满足 Cron、运行时段或环境筛选条件。手动执行不会改变周期或启停状态，执行前核对目标环境、参数和影响范围。
- 开启防重叠时，手动和自动执行按计划 ID 共用锁，默认有效期 24 小时。多个进程应共享锁存储。不同计划调用同一处理器时仍可能并行。
- 在目标环境用 `go run . schedule:list` 核对新进程加载的计划，System 的计划名是 `system.schedule.<ID>`。`schedule:run` 会执行到期任务，只在确认环境和执行范围后使用。

## 验收

直接测试业务函数的参数错误、时间边界和重复执行。分别验证停用计划与停用处理器所属插件的行为。手动执行时同时检查 HTTP 状态、业务码和执行记录。处理器失败可能返回 HTTP 200、`code=400`，防重叠锁冲突返回 HTTP 409。检查记录中是否包含敏感参数。参见 `plugins/system/tests/schedule_test.go`。仅注册处理器时，不创建、启用或执行真实计划。
