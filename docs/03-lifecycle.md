# 插件启停

在项目根目录执行以下命令，将 `announcement` 替换为已注册的插件 ID。

```sh
go run . migrate
go run . catch:plugin:list
go run . catch:plugin:enable announcement
go run . catch:plugin:disable announcement
```

注册时合并 `Manifest.Requires` 与 `Manifest.Dependencies.Plugins`。启用顺序和停用保护都使用合并后的插件关系。`Backend` 记录 Go 模块版本，`web/package.json` 管理前端依赖，两者都不参与插件启停。

- **启停状态**　`catchadmin_plugins` 按 `plugin_id` 保存启用记录。插件及其全部传递依赖都有启用记录时，插件才生效。停用会删除该插件的记录。标记为 `Permanent` 的插件启用后无法停用。例如，B 直接或间接依赖 A。只要 B 的启用记录仍在，就不能停用 A，即使 B 因缺少其他依赖而未生效。[状态管理](../internal/lifecycle/manager.go)
- **查询**　`catchadmin.From(ctx).List(ctx)` 按插件 ID 返回有效状态及反向操作的限制。`catch:plugin:list` 同时显示清单中的标题和描述。`Active(ctx)` 按注册顺序返回已启用清单，只需插件 ID 时用 `ActiveIDs(ctx)`。路由、鉴权与导航共用当前请求开始时的插件状态。[Runtime](../catchadmin.go)
- **启用钩子**　启用时先检查依赖。插件声明了 `BeforeEnable` 时，使用 `go run . catch:plugin:enable <id> [setup]`，命令调用 `EnableWith(ctx, id, setup)`，省略参数时传入空字符串。后台直接调用 `Enable(ctx, id)` 启用这类插件会遇到 `setup` 限制。停用后再次启用会重新执行钩子，已有启用记录时跳过钩子。
- **管理页**　`GET /admin/plugins` 在启停受限时返回 `restriction`。其中 `code` 为 `setup`、`permanent`、`missing_dependencies` 或 `active_dependents`。后两类的 `plugins` 列出有关插件 ID，包含传递依赖。列表提示使用请求快照，提交时按数据库当前记录复核相同规则。未知插件返回 HTTP 404，启停冲突返回 HTTP 200、业务码 400，`msg` 说明冲突原因。
- **路由与命令**　停用后路由保留，请求返回 404。插件命令在 Run 时检查状态，停用则返回错误。[注册入口](../register.go)
- **启用事务**　依次执行可选的 `BeforeEnable(ctx, setup)`、分发 `plugin.Enabling`、写入启用记录。监听器在分发时执行，任一步返回错误都会回滚通过该事务上下文写入的数据。
- **事件**　`plugin.Listen` 对事务内的普通事件在提交后检查状态。`ListenAtDispatch` 在分发时检查。停用会跳过回调，查询状态失败会返回错误。[监听器](../plugin/definition.go)
- **固定任务**　`Ticks` 在调用 `Run` 前检查插件及其依赖的状态。`ScheduledCalls` 在 `When` 中检查。停用后固定计划仍在 `schedule:list` 中可见，后续触发会跳过业务回调。已通过检查的任务可以执行完毕。
- **动态计划**　构建调度表时只调用已启用插件的 `LoadScheduledTasks`。提供计划的插件停用后，重新运行 `schedule:list` 不会加载它的计划。执行前还要检查计划来源和处理函数所属插件是否都已启用。[任务注册](../register.go)
- **迁移与种子**　分别运行 `migrate` 和 `db:seed` 执行已注册的迁移和种子。

多个应用实例共享数据库时，一个实例提交的启停变更对其他实例可见。事务内派发的普通事件在提交后按当时的状态决定是否执行。[跨连接状态测试](../tests/lifecycle/manager_test.go) · [提交后监听测试](../tests/feature/catchadmin_test.go)

## 网页初始化

使用内置 Admin 插件的全新项目在根目录运行 `go run .`，打开 `http://127.0.0.1:8000/`。首页会跳转到 `/install`。也可以指定监听地址，例如 `go run . serve --host=127.0.0.1 --port=8080`。原有 `main.go` 和 `ServiceProvider` 注册方式保持不变。

默认只接受本机直接访问，无需输入密钥。远程安装需在应用配置中填写部署时指定的密钥。页面支持中英文和深浅色主题，默认跟随系统。静态资源由 Core 嵌入。侧边预览实时显示配置，密码仅显示设置状态。图表和表名为示例。

1. **应用配置**　设置应用名称、后端地址和 API 前缀。未设置 `APP_ENV` 的本机安装生成本地开发配置。含 Vue 后台的本地源码项目默认安装 npm 和 pnpm 依赖。在支持的 Unix 本机 `go run .` 环境中，安装成功后自动运行 `npm run dev` 启动后端、队列和 Vue。这会执行项目脚本，仅用于信任的源码。生产环境不安装前端依赖。
2. **数据库配置**　选择 SQLite 时使用项目内的 `storage/database/catchadmin.sqlite`，确认安装后才创建文件。选择 MySQL 或 PostgreSQL 时填写专用空库连接。测试连接不会写库。库不存在时，勾选允许创建，安装时使用有建库权限的账号。
3. **创建管理员**　设置首个超级管理员，「确认初始化此数据库」默认开启，关闭后不能开始安装。点击「开始安装」前请核对目标库。管理员凭证通过子进程标准输入交给 Admin 的安装监听器，沿用原有账号校验和授权逻辑。
4. **安装完成**　安装页通过 SSE 实时显示命令、依赖安装进度、每项数据库迁移、启用的插件和管理员创建结果。只显示可识别的进度行，保留最近 16 KiB，刷新后可继续查看。远程访问需重新输入密钥。服务重启后，安装页检查后端和本项目配置的 Vue 后台，并停留在完成页。宿主的 Vite 开发服务默认自动打开登录页。若未打开，点击「登录管理后台」。等待约 30 秒后若后端已就绪、Vue 仍未启动，页面保留登录链接。

网页安装使用临时目录 `.catchadmin-install/` 保存待生效的私有配置。该目录含数据库凭证，不要提交或对外提供下载。迁移和插件初始化成功后才将配置发布为根目录 `.env`，写入 `storage/installed.lock`。文件系统需要支持同目录树的硬链接。Unix 服务在成功响应发出后替换当前进程并加载正式配置。宿主默认的 `storage/framework/air` 目录由 Air 优先重载。若浏览器断开或 Air 未重载，服务在安装成功约 10 秒后自行切换。Windows 或进程替换失败时，按提示重新启动服务。仅初始化后端时，Vue 后台仍需单独部署或启动。

**安装范围**　普通 CLI 命令和测试环境不启用网页安装。存在 `.env`、安装锁、外部数据库配置、应用密钥或预设管理员密码时，安装向导不会接管服务。数据库故障也不会触发重新安装。可通过进程环境变量 `CATCHADMIN_WEB_INSTALL=false` 禁用此功能。框架的 `/up` 在安装期间仍可返回成功，不代表业务已经初始化。

**远程部署**　推荐通过 SSH 端口转发访问本机安装页，生产部署请显式设置 `APP_ENV=production`、`APP_DEBUG=false` 和正式 `APP_URL`。如需直接开放远程安装，必须配置生产环境、HTTPS 应用地址和至少 32 字节的随机 `CATCHADMIN_INSTALL_TOKEN`，并确保框架能够识别真实 HTTPS 请求。反向代理需保留原始 Host 并正确配置信任边界。安装后移除该进程变量，持久化 `.env` 和安装锁。多副本部署只启动一个安装实例。

**失败恢复**　先核对原数据库和已完成的迁移。网页重试需使用原连接信息，保留已生成的应用密钥。若服务被强制中止，确认没有其他安装进程后再处理遗留的 `.catchadmin-install/running` 锁。已有 `.env` 或旧项目请用 `catch:install` 继续，已有超级管理员会保留。不要通过删除配置来重置管理员。

## 后台初始化

在项目根目录运行 `laravel catch:install`。只需后端时追加 `--skip-frontend`。[安装器](../internal/installer/command.go)生成配置后重新加载应用，调用框架原生迁移，以 `catchadmin_installation` 中的 `plugins` 步骤判断是否完成初始化。首次安装按依赖顺序在事务内启用全部注册插件，已启用的插件跳过初始化。重跑时仅补齐缺失的常驻插件及其传递依赖，保留其他插件的停用状态。

安装向导默认使用系统语言，中文系统显示简体中文，其他情况显示英文。创建器通过安装子进程的 `APP_LOCALE` 传递本次语言。单独运行安装命令时，也可在终端临时指定语言，例如 `APP_LOCALE=en go run . catch:install`。安装语言不会覆盖项目 `.env` 中的语言配置。

交互安装先选择数据库类型，默认 PostgreSQL，也可选择 MySQL 或 SQLite。若 `.env` 已有连接，回车即可沿用，也可重新选择驱动并填写连接信息。数据库检查通过后再设置应用信息。连接失败时，向导会说明原因，并允许只重填数据库。检查通过后才写入 `.env`，保留已有的 `APP_KEY`、注释和自定义配置。交互安装时，向导会自动创建缺失的数据库，连接账号需有建库权限。生产环境仍需单独确认迁移。

安装时，终端在同一行滚动显示当前迁移名，完成后显示本次执行的迁移数量。输出重定向到日志时只保留汇总，迁移失败会保留错误详情。单独运行 `laravel migrate` 仍会逐条输出。

SQLite 需要在宿主的 `laravel.Options.Drivers` 注册 `go.laravel.com/db/sqlite` 提供的 `sqlite.Driver`。交互安装输入项目内相对路径，默认值为 `storage/database/catchadmin.sqlite`。自定义目录请预先创建。外部环境变量也可以指向已存在的私有目录，例如 `DATABASE_URL=sqlite:///srv/app-data/admin.sqlite`。不要同时配置读写分离。安装时拒绝内存库、URI 参数和无关数据库。若库仍有日志文件，请先正常停止写入并确认数据库已完整关闭。

首次迁移会在应用表之前创建 `catchadmin_installation`，插件初始化记录与启用操作在同一事务提交。已完成的迁移会保留，中断后重新运行 `catch:install` 即可继续。已有迁移记录的库必须同时具备 `catchadmin_installation` 表和对应的安装迁移记录。仅有 Laravel 应用迁移或插件状态迁移时，安装器会停止。MySQL 若在单条迁移内部中断并留下未登记的表结构，需先核对该迁移，安装器不会自动删表或补记迁移。

完整安装会在迁移前按当前模式检查前端配置。`VITE_ADMIN_ROUTE_PREFIX` 需与 `CATCHADMIN_ROUTE_PREFIX` 一致，`VITE_ADMIN_PROXY_TARGET` 和 `VITE_API_PROXY_URL` 需与 `APP_URL` 指向同一后端。缺失配置自动补入 `frontend/.env.local`，已有冲突时按提示修改对应文件或环境变量再重试。初始化插件和管理员后，安装器依次在项目根目录运行 npm，在 `frontend/` 运行 pnpm。两个命令共用一行“正在安装依赖”提示。成功时只显示“依赖安装完成”，失败时显示出错的命令和该命令的日志。`--skip-frontend` 跳过前端检查、配置写入和依赖安装。

Docker 等环境通过进程传入的 `DATABASE_URL` 优先使用，安装器不会将其写入 `.env`。外部连接失败时，修正进程配置再重试。`--no-interaction` 要求数据库已存在且连接可用，无法自动确认生产迁移。

本地交互安装成功后，`catch:install` 在项目根目录自动运行 `laravel dev`，未安装 Laravel CLI 时运行 `npm run dev`。首次安装和重新安装的行为相同。按 Ctrl+C 停止服务。仅需安装时执行 `laravel catch:install --no-dev`。使用 `--skip-frontend`、非交互安装或非本地环境时跳过自动启动。设置 `CATCHADMIN_NO_DEV=1`、`CATCHADMIN_CREATOR=1` 或非空 `CI` 时也会[跳过自动启动](../internal/installer/dev.go)。

每次安装都在启用阶段结束后分发 `plugin.Installing`。所有安装监听器成功返回后，才记录 `catchadmin_installation` 的 `completed` 步骤。插件通过 `plugin.ListenAtDispatch` 注册可重复执行的初始化逻辑。Admin 在此时引导设置首个超级管理员，创建账号和授权共用一个事务。交互安装时按回车使用默认账号 `admin`，也可以自定义账号。密码输入时可见，校验通过后直接创建账号。非交互安装使用账号 `admin` 和进程环境变量 `CATCHADMIN_ADMIN_PASSWORD` 提供的密码。已有管理员但没有超级管理员时，安装会停止并报告缺少超级管理员。菜单在插件启用时同步，超级管理员引导只负责账号和身份。

`admin` 和 `system` 启用后受永久保护。手动执行 `permission:sync:menus` 会补齐所有已注册插件的缺失权限节点。后续启用业务插件时，只补齐当前插件声明的菜单和权限。首次安装按依赖顺序启用插件，因此跨插件按钮可以挂到已启用依赖的页面。[插件声明](https://github.com/catch-admin/go/blob/main/plugins/admin/plugin.go) · [安装引导](https://github.com/catch-admin/go/blob/main/plugins/admin/commands/install.go) · [菜单同步](https://github.com/catch-admin/go/blob/main/plugins/admin/commands/sync_menus.go)
