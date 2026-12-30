---
name: catchadmin-file
description: 在 CatchAdmin 接入文件中心、图片上传和附件选择，处理私有文件的授权预览、下载与分享限制。
---

# 接入业务附件

使用 System 文件中心前，核对 `plugins/system/files/`、`plugins/system/README.md`、插件启用状态和业务字段类型。业务插件在 `Manifest.Requires` 或 `Manifest.Dependencies.Plugins` 直接声明 `system`。使用 Admin 的认证和授权中间件时还需直接声明 `admin`，路由先挂 `middleware.Authenticate{}`，再按动作挂 `middleware.Permission{}`。

## 上传与保存

- 由业务接口上传时，先验证业务动作和目标记录。普通文件调用 `files.Upload`，图片调用 `files.UploadImage`，传当前请求、`*web.Upload` 和 `files.Options`。上传服务按当前管理员和配置校验、选盘并登记。上传成功后在业务事务中保存返回的 `file.ID`。
- 管理员登录后即可调用 `POST /upload/file` 和 `POST /upload/image`，无需单独授予上传权限。文件中心的查看、移动和删除仍需授权。`adminRequest` 负责前缀。每次提交一个 multipart `file`，目录可传 `folder_id`。
- 文件中心关联字段优先保存 ID，`url` 可能为 `null`。字段类型与接口声明保持一致，区分文件 ID、存储路径和 URL。上传和保存业务记录是不同步骤，业务保存失败时核对已登记文件，避免重复上传或误删共享文件。
- `files.Options` 只有 `FolderID`。`files.Upload` 和 `files.UploadImage` 在内部选取默认盘并写入，无法通过参数强制使用私有盘。提前调用 `files.Default` 也无法保证后续写入同一个盘。业务要求强制私有时，选用能在写入前检查实际目标盘并拒绝公开盘的上传流程。
- 关联已有文件时先验证业务权限和数据范围，用 `files.Find` 查询文件，再用 `files.ByCode(ctx, file.Disk)` 检查原盘的 `IsPublic`。空 URL 或未填充的展示字段无法证明文件私有。

## Vue 表单

查看 `frontend/src/components/core/forms/` 中的 `FileUpload`、`ImageUpload`、`AttachmentPicker` 和 `file-upload/useUpload.ts`。

- 标准组件的 `v-model` 绑定路径或路径数组。字段需要 ID 时，本地上传从 `success` 事件的文件对象取 `id`。文件库选择不会触发该事件，外层选择器也只返回路径。
- 需要从文件库取 ID 时，直接接入 `attachment-picker/dialog.vue`。用 `v-if="open"` 挂载，`@closed` 时设置 `open = false`。给 `existing` 传入表单当前保留的 ID 数组（无附件时传 `[]`），这些文件不可重复选择，多选时还会占用 `limit` 额度。
- `@confirm` 只返回本次新选的文件详情数组。单选用首项的 `id` 替换原值。多选传 `multiple`，将新增 ID 与表单保留的 ID 去重合并。验证先移除再追加附件，保存后只有保留项和新增项。
- 从文件库选择附件需要 `permission.files.index` 和 `permission.files.show`。加载图片缩略图时再检查 `permission.files.download`，缺少下载权限时显示图标，仍可选择附件。
- 编辑回显时按原附件关联填充预览信息，移除或替换时同步更新待提交的 ID。上传未完成时阻止提交。验证私有文件没有公开 URL 时仍能通过授权接口访问。

## 读取与验收

下载路由需要登录和动作授权。验证业务记录的访问权限和附件关联后，用 `plugins/admin/auth` 取得动作的数据范围，传给 `files.Find` 查询未删除的文件。若路由复用其他权限，查询范围应使用与中间件一致的动作键。范围可能覆盖整个部门或所有人。仅限本人时按业务归属校验，要求本人上传时再核对 `file.CreatorID`。

`files.Download` 与 `files.Preview` 都会处理 `share_minutes`。以下示例假设业务授权和附件关联已核验，路由名就是权限键，接口只允许下载，显式拒绝分享参数（含空值）。

```go
if r.URL.Query().Has("share_minutes") {
    return api.Fail(api.NewError(http.StatusForbidden, "core.http.403"))
}
scope, err := auth.VisibleAdmins(r, r.Route().Name)
if err != nil {
    return api.Fail(err)
}
file, err := files.Find(r, scope, id)
if err != nil {
    return api.Fail(err)
}
return files.Download(r, file)
```

上述检查只约束当前接口。文件中心的 `GET /files/{id}/content` 也能下载、预览和生成链接。文件级限制须在所有入口一致执行，或将受限文件隔离到不经通用入口的私有存储。

允许分享时，先校验分享权限和有效期。本地私有盘可返回限时链接 JSON，按 `plugins/system/operations.go` 的 `FileContent` 和 `FileShare` 分别声明下载与 `When: "share_minutes"` 分支。

`files.Preview` 只对支持的图片内联预览。读取已授权的大文件用 `files.Open`，成功后关闭流。独立报表通过 `files.Default` 写入并保存磁盘编码与对象键，后续用 `files.ByCode` 读取原盘。

测试有效上传、扩展名或大小不符、无权关联、已删除文件和切换默认盘后读取已关联的附件。对业务和通用入口分别验证跨用户访问与分享限制。参考 `plugins/system/tests/file_test.go` 和 `files_api_test.go`。
