---
name: catchadmin-dictionary
description: 将 CatchAdmin 业务字段接入 System 数据字典，处理选项读取、保存校验、停用值回显和 Vue 标签。
---

# 使用业务字典

确认选项可以向已登录的管理员共享，再使用 System 数据字典。敏感选项应通过单独授权的接口读取，避免录入共享字典。接入前确认 System 已启用，在业务插件的 `Manifest.Requires` 或 `Manifest.Dependencies.Plugins` 中直接声明 `system`。

## 读写规则

以会员等级 `member_level` 为例。业务表保存字符串键值，如 `"01"`。保持前导零，不保存字典项 ID 或展示文案。以下 `models` 指 `plugins/system/models`。

| 操作 | 做法 |
| --- | --- |
| 新增 | `models.ValidDictValue(ctx, "member_level", input.Level)`，要求字典及选项均启用 |
| 编辑 | 从已授权的业务记录取得当前值，调用 `models.ValidDictChange(ctx, "member_level", member.Level, input.Level)` |
| 单条回显 | `models.DictOptions(ctx, "member_level", member.Level)` 包含当前记录持有的停用项。只需展示信息可用 `models.FindDictItem` |
| 列表展示 | 汇总当前页已授权记录中的键值，每个编码调用一次 `models.DictOptions(ctx, code, values...)` |

两个校验函数都返回 `(bool, error)`。有错误时向上传递，返回 `false, nil` 时报告字段校验错误。编辑允许保留记录已保存的值。用服务端读到的值作为 `ValidDictChange` 的第三个参数，不接受客户端对原值的声明。部分更新先区分字段省略和明确清空。

## 选项与页面

- 业务记录按当前动作授权和限定数据范围。共享接口 `GET /admin/dict-options/{code}`（默认前缀）只要求管理员登录，管理字典和字典项另需动作权限。分别处理未知编码、无选项和请求失败。
- 从 `@plugins/system/web/api` 导入 `getDictOptions`。编辑时用 `getDictOptions(code, { current_value: stored })`，多选用 `current_values`。两者合计最多 50 个值，每个值最多 128 个 Unicode 码点。这两项限制由 HTTP 接口执行。
- 从 `@plugins/system/web/components/DictSelect.vue` 等路径导入组件。`DictSelect`、`DictRadio` 单选绑定字符串，`DictSelect multiple` 绑定字符串数组。展示用 `DictTag`。页面获取选项后，将有序数组传给组件的 `options`。
- 共享接口按请求中的值返回匹配的停用项，不校验调用者是否持有对应业务记录。组件的 `fieldOptions` 仅在当前字段选中该值时显示停用项，移除后不能重新选择。缺失的键值显示为失效。需保留原含义时停用选项，避免删除后复用键值。

## 验收

验证访客无法读取共享选项，已登录且无字典管理权限的管理员可以读取。用同一键值分别测试启用时新增、停用后新增、编辑时保留已保存的值、其他记录改为停用值和缺失标签。验证回显参数超出数量或长度限制时返回校验错误。检查表单提交、列表标签和持久化字符串。参考 `plugins/system/tests/dict_values_test.go` 及 `plugins/system/web/components/dictOptions.ts`。
