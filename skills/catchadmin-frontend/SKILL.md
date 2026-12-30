---
name: catchadmin-frontend
description: 开发 CatchAdmin 插件的 Vue 后台页面、组件和 SSE 流式请求，扩展工作台（Dashboard），排查菜单路由、表格筛选和表单回显。
---

# 开发 Vue 后台

先确认编译 `plugins/<id>/web/` 的前端工程。Vue 后台在 `frontend/` 使用 pnpm，根目录的 Inertia React 页面有独立工具链。检查对应的 `package.json`、锁文件、Vite 别名、tsconfig 和请求客户端。

## 找到页面入口

- 需要菜单授权的页面在 `Manifest.Menus` 声明。`Component: "/plugins/announcement/item"` 对应 `plugins/announcement/web/pages/item/index.vue` 或 `pages/item.vue`。
- 通用路由由 `web/route.ts` 默认导出 `AppRouteRecord[]`。默认登录后可访问，允许游客访问的顶层路由设 `meta.isPublic: true`。`meta.isHide` 只控制展示。停用插件后已发布的前端路由仍可能存在，处理 API 不可用的情况。
- 跨页面顶栏入口放在 `web/header.vue`，用 `useAction().hasAction` 控制按钮，面板首次打开再异步加载。

### 扩展工作台

在插件的 `web/dashboard.ts` 从 `@/types/dashboard` 导入类型 `DashboardWidget`，用 `export default [...] satisfies DashboardWidget[]` 声明组件。参考 `plugins/monitor/web/dashboard.ts`，无需修改 Admin。新增或移除清单后重新构建前端。

- 每项声明全局唯一的 `key`（`插件名.组件名`）、`slot`、动作权限 `permission` 和 `component: () => import('./dashboard/example.vue')`。工作台按权限筛选后再加载组件。组件监听 `refreshAt` 时间戳刷新数据。
- `card` 在右栏展示所有获授权的卡片。`alerts` 按发现顺序选取第一个获授权的组件，显示在「安全提醒」标签中。
- 提醒组件用 `active` 控制显示，未选中时也要通过 `summary` 事件上报 `DashboardAlertSummary`。请求成功或失败都要上报 `loading: false`，让工作台选定初始标签。

## 控制操作入口和数据加载

- 用 `useAction().hasAction` 控制按钮、菜单项和详情入口。入口已检查动作权限时，点击回调只处理业务，保留参数校验、防重复提交等约束。
- 页面或列表 Hook 按各自的动作权限决定是否加载列表、统计和选项，首次加载与刷新遵循同一条件。权限变化时取消旧请求并清空失效数据。API 方法只处理请求和响应，不读取角色或动作权限，也不用空结果代替拒绝访问。
- 需要动作权限的接口由服务端校验。登录后共享的接口按业务要求核验资源归属。前端不按固定角色名称或超级管理员身份推断动作权限。明确的账号保护、数据范围配置资格等业务规则单独保留。

## 复用后台组件

在项目根目录用 `go run . catch:inspect --component=AdminTablePanel --json` 查声明和用例，按实际文件核对 props、事件、插槽和自动导入。开发命令使用 `APP_ENV=local` 或 `APP_ENV=testing`。

| 需求 | 组件与 Hook | 核对行为 |
| --- | --- | --- |
| 分页、筛选 | `useTable`、`AdminTablePanel`、`AdminSearchBar` | 新搜索回第一页、清空条件、请求取消、失败状态 |
| 非分页列表和选项 | `useAsyncList` | 传递 `signal`，避免旧请求覆盖新数据或失败后清空已有选择 |
| 新建与编辑 | `useFormDialog`、`AdminFormDialog`、`AdminForm`、`useFormSubmit` | 初始值、切换记录、校验错误、重复提交 |
| 行操作 | `useAction`、`useRowAction`、`TableActionButton` | 动作权限、确认、提交中禁用、成功刷新 |

`AdminForm` 与 `AdminSearchBar` 的控件属性放在 `props`。点分字段在表单中对应嵌套对象，搜索栏保留原始查询键。远程选项独立核对权限、已有值和取消请求。接入 System 字典或附件时分别查 `catchadmin-dictionary`、`catchadmin-file`。

编辑可选文本时，`AdminForm` 收到空字符串或 `undefined` 会删除对应字段。CRUD 生成的表单仅对用户改动过且已清空的可选只写字符串补 `null`。普通可读写文本清空后可能被省略，导致保存后仍显示原值。按更新契约区分未修改和主动清空，接口允许且约定用 `null` 清空时才显式发送。分别检查两种操作的请求体和保存后回显。

## 导入与请求

- 插件内用相对路径。跨插件显式导入用 `@plugins/<id>/web/...`，禁止多层 `../` 跨插件。公共代码用 `@/`，图片用 `@imgs/`。使用其他插件的接口时，在 Go 入口的 `Dependencies.Plugins` 或 `Requires` 声明直接依赖。插件专用运行时包写在 `web/package.json` 的 `dependencies`，安装后检查宿主共享锁文件。
- 后台从 `web/components/public/` 第一层按需导入公开组件。文件名以首字母大写的插件 ID 开头，后接 PascalCase 名称。静态模板可直接使用，脚本和动态组件显式导入。
- 沿用插件的请求文件布局。Admin 的 `web/api.ts` 从 `./types/api.generated` 导入 `Operations`，CRUD 生成的 `web/api/<资源>.ts` 从 `../types/api.generated` 导入。两者都复用 `adminRequest` 处理前缀、令牌和语言。查询放 `params`，请求体放 `data`。普通 JSON 成功时直接使用已解包的值，分页用 `adminRequest.page<Row>`，保留 `data/current/size/total` 并传递 `signal`。
- 按 `Operations` 中各自动作的 `body` 类型分别构造创建和编辑请求。缺少类型或发生漂移时按 `catchadmin-api` 核对 Go 契约与所有受影响插件。
- HTTP 200 仍可能是业务失败，避免重复提示。普通 JSON 请求收到 HTTP 422 时，`HttpError.data` 保留完整响应体，检查其中的 `data` 是否包含字段错误再回填。插件中英文语言文件写相对键，模板用 `$t('announcement.item.limit', { max })`，仅放可公开文案。
- POST 事件流用 `adminRequest.stream({ url, data, signal })`。交给 SSE 解析器处理跨块事件，停止或卸载时中止请求。流式请求的错误只保留消息和错误码，即使 HTTP 状态为 422，也不能从 `HttpError.data` 读取字段错误。

## 验收

按影响在前端工程运行测试、Lint 和构建。标准后台用 `pnpm run test:access`、`pnpm run lint`、`pnpm run build`。浏览器验证菜单进入、重置、保存、错误回显和受限角色操作。公共组件改动回归实际使用页，后端权限用 HTTP 另验。
