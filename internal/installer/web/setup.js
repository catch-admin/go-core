import { icon, preview } from './preview.js'
const form = document.querySelector('form')
const fields = form.elements
const $ = (id) => document.getElementById(id)
const steps = [...form.querySelectorAll('fieldset')]
const labels = document.querySelectorAll('[data-en]')
for (const el of labels) el.dataset.zh = el.textContent
let en = !navigator.language.startsWith('zh')
const localToken = document.querySelector('meta[name="setup-token"]').content
const APP = 0,
  DATABASE = 1,
  ADMIN = 2,
  FINISH = 3
let step = APP
let production = !localToken
let frontend = false
let canStartDev = false
let loginReady = false
let status = ''
let error = ''
const t = (zh, english) => (en ? english : zh)
const messages = {
  key: ['请检查远程安装密钥。', 'Check the remote setup key.'],
  network: ['连接中断，请刷新页面。', 'Connection lost. Reload the page.'],
  invalidDB: ['请检查主机、端口和数据库名称。', 'Check the host, port and database name.'],
  db_authentication: ['数据库账号或密码错误。', 'Database authentication failed.'],
  sqlite_file: ['请检查数据库文件、目录权限和未完成的写入。', 'Check the SQLite file, permissions and pending writes.'],
  db_missing: ['数据库不存在。可勾选安装时创建。', 'Database not found. Allow creation during setup.'],
  db_unrelated: ['数据库已有数据，请选择空库。', 'This database is not empty. Select an empty one.'],
  db_unauthorized: ['数据库权限不足。', 'Insufficient database permissions.'],
  database: [
    '数据库连接失败，请检查地址、权限和网络。',
    'Connection failed. Check the address, permissions and network.',
  ],
  pending: ['上次安装尚未完成，请使用原数据库连接信息。', 'Use the same database credentials to resume setup.'],
  busy: ['已有安装任务，请检查服务端状态。', 'Another installation is in progress. Check the server.'],
  environment: ['与进程环境变量冲突，请检查应用配置。', 'The settings conflict with the server environment.'],
  app: ['请检查应用名称、后端地址和接口前缀。', 'Check the application name, URL and API prefix.'],
  files: [
    '无法保存配置，请检查目录权限及已有配置。',
    'Cannot save settings. Check permissions and existing configuration.',
  ],
  frontend: ['请检查 Node.js、npm、pnpm 和前端配置。', 'Check Node.js, npm, pnpm and frontend settings.'],
  migration: [
    '迁移失败。请核对表结构和迁移记录后重试。',
    'Migration failed. Check the schema and migration history before retrying.',
  ],
  plugin: [
    '插件或管理员初始化失败。请检查插件配置及账号密码后重试。',
    'Check plugin settings and administrator credentials before retrying.',
  ],
  admin: [
    '请检查账号和密码长度，密码首尾不能有空格。',
    'Check credentials and length. Avoid leading or trailing spaces.',
  ],
  match: ['两次输入的密码不一致。', 'Passwords do not match.'],
  confirm: ['请确认数据库和安装选项。', 'Confirm the database and setup options.'],
  checking: ['正在检查配置', 'Checking configuration'],
  dependencies: ['正在安装前端依赖', 'Installing frontend dependencies'],
  migrate: ['正在执行数据库迁移', 'Running migrations'],
  plugins: ['正在初始化插件和管理员', 'Setting up plugins and administrator'],
  done: ['安装成功，正在重启', 'Installed. Restarting the server'],
  waiting: ['正在等待 Vue 后台启动', 'Waiting for the Vue app'],
  online: ['安装完成', 'Installation complete'],
  manual: ['安装已完成，请重启服务', 'Installed. Restart the server manually'],
}
const themeKey = 'catchadmin.installer.theme'
const systemTheme = matchMedia('(prefers-color-scheme:dark)')
let userTheme
try {
  userTheme = localStorage.getItem(themeKey)
} catch {}
function setTheme(dark) {
  document.body.classList.toggle('dark', dark)
  const toggle = document.querySelector('.theme-switch')
  if (toggle) {
    const label = dark ? t('浅色模式', 'Light mode') : t('深色模式', 'Dark mode')
    toggle.title = label
    toggle.setAttribute('aria-label', label)
    toggle.innerHTML = icon(dark ? 'sun' : 'moon') + '<span>' + label + '</span>'
  }
}
function toggleTheme() {
  const dark = !document.body.classList.contains('dark')
  userTheme = dark ? 'dark' : 'light'
  try {
    localStorage.setItem(themeKey, userTheme)
  } catch {}
  setTheme(dark)
}
systemTheme.addEventListener('change', (event) => {
  if (!userTheme) setTheme(event.matches)
})
setTheme(userTheme ? userTheme === 'dark' : systemTheme.matches)

const nav = [...document.querySelectorAll('.step')]
const logPanel = $('log-panel')
let busy = false
for (const marker of document.querySelectorAll('[data-icon]')) marker.outerHTML = icon(marker.dataset.icon)
for (const node of document.querySelectorAll('[data-placeholder]')) node.dataset.zhPlaceholder = node.placeholder
for (const node of document.querySelectorAll('[data-help]')) node.dataset.zhHelp = node.dataset.tip
for (const button of document.querySelectorAll('.eye')) {
  button.onclick = () => {
    const input = $(button.getAttribute('aria-controls'))
    input.type = input.type === 'password' ? 'text' : 'password'
    button.innerHTML = icon(input.type === 'text' ? 'closed' : 'eye')
  }
}
function render() {
  document.documentElement.lang = en ? 'en' : 'zh-CN'
  $('language').querySelector('span').textContent = t('English', '简体中文')
  setTheme(document.body.classList.contains('dark'))
  for (const node of labels) node.textContent = en ? node.dataset.en : node.dataset.zh
  for (const node of document.querySelectorAll('[data-placeholder]'))
    node.placeholder = t(node.dataset.zhPlaceholder, node.dataset.placeholder)
  for (const node of document.querySelectorAll('[data-help]'))
    node.dataset.tip = node.ariaLabel = t(node.dataset.zhHelp, node.dataset.help)
  for (const button of document.querySelectorAll('.eye'))
    button.ariaLabel = t('显示或隐藏密码', 'Show or hide password')
  const complete = step === FINISH && ['online', 'manual'].includes(status)
  nav.forEach((button, i) => {
    const done = i < step || complete
    button.disabled = busy || step === FINISH || i >= step
    button.classList.toggle('active', i === step && !complete)
    button.classList.toggle('done', done)
    button.setAttribute('aria-current', i === step ? 'step' : 'false')
    button.querySelector('b').innerHTML = done ? icon('check') : String(i + 1)
  })
  steps.forEach((panel, i) => {
    panel.hidden = i !== step
    panel.disabled = panel.hidden || (busy && i === DATABASE)
  })
  $('back').hidden = step === APP
  $('back').disabled = $('edit').disabled = busy
  document.querySelector('.actions').hidden = step === FINISH
  $('next').disabled = busy || step === FINISH || (step === ADMIN && !fields.confirm.checked)
  $('next').querySelector('span').textContent =
    busy && step === DATABASE
      ? t('正在测试连接…', 'Testing…')
      : [t('下一步', 'Continue'), t('测试连接并继续', 'Test and continue'), t('开始安装', 'Install')][step] || ''
  $('mode').textContent = production ? t('生产环境', 'Production') : t('本地开发', 'Local')
  const sqlite = fields.driver.value === 'sqlite'
  $('sqlite-note').hidden = !sqlite
  for (const group of form.querySelectorAll('[data-network]')) {
    group.hidden = sqlite
    for (const field of group.querySelectorAll('input')) field.disabled = sqlite
  }
  $('target').textContent = sqlite
    ? 'SQLite'
    : (fields.driver.value === 'mysql' ? 'MySQL' : 'PostgreSQL') + ' · ' + fields.host.value + ':' + fields.port.value
  $('database-label').textContent = sqlite ? 'storage/database/catchadmin.sqlite' : fields.database.value
  $('error').textContent = error ? t(...(messages[error] || messages.database)) : ''
  if (step === FINISH) {
    steps[FINISH].classList.toggle('complete', complete)
    document.querySelector('.stamp').hidden = !complete
    $('progress').hidden = complete
    $('logToggle').hidden = !complete
    $('stage').textContent = complete ? t(...messages[status]) : t('正在安装', 'Installing')
    $('detail').textContent = complete
      ? ''
      : t('正在初始化管理后台，请保持页面打开。', 'Setting up the dashboard. Keep this page open.')
    if (loginReady) {
      $('detail').textContent = t(
        '管理后台已就绪。若登录页未自动打开，请点击下方按钮。',
        'Your dashboard is ready. If the login page did not open, use the button below.',
      )
    } else if (status === 'online') {
      $('detail').textContent = $('login').hidden
        ? t('后端已就绪，请单独部署或启动 Vue 后台。', 'Backend ready. Deploy or start the Vue app separately.')
        : t('后端已就绪，请确认 Vue 后台已启动后再登录。', 'Backend ready. Start the Vue app before signing in.')
    }
    if (status === 'manual')
      $('detail').textContent = t(
        '请重新启动后端，再打开管理后台登录。',
        'Restart the backend, then open the dashboard.',
      )
    $('copy').querySelector('span').textContent = t('复制', 'Copy')
    updateLogToggle()
    const progress = document.querySelector('progress')
    progress.value = ['checking', 'dependencies', 'migrate', 'plugins', 'done'].indexOf(status) + 1 || 5
    document.querySelector('.meter strong').textContent = t(...messages[status])
    document.querySelector('.meter span').textContent = progress.value + '/' + progress.max
  }
  preview(step, step === FINISH ? t(...messages[status]) : '')
}
function show(i, problem = '') {
  step = i
  error = problem
  render()
  if (matchMedia('(pointer: fine)').matches) {
    steps[i].querySelector('input:enabled:not([type=radio])')?.focus({ preventScroll: true })
  }
}
function updateLogToggle() {
  $('logToggle').setAttribute('aria-expanded', String(!logPanel.hidden))
  $('logToggle').querySelector('span').textContent = logPanel.hidden
    ? t('查看安装日志', 'Show log')
    : t('收起安装日志', 'Hide log')
}
$('logToggle').onclick = () => {
  logPanel.hidden = !logPanel.hidden
  updateLogToggle()
  if (!logPanel.hidden) $('commands').scrollTop = $('commands').scrollHeight
}
$('copy').onclick = async () => {
  try {
    await navigator.clipboard.writeText($('commands').textContent)
    $('copy').querySelector('span').textContent = t('已复制', 'Copied')
  } catch {
    const selection = window.getSelection()
    selection.selectAllChildren($('commands'))
    $('copy').querySelector('span').textContent = t('请手动复制', 'Copy manually')
  }
}

async function request(path, data, stream = false) {
  const res = await fetch('/install/' + path, {
    method: data ? 'POST' : 'GET',
    headers: {
      Accept: stream ? 'text/event-stream' : 'application/json',
      'X-Install-Token': localToken || $('key').value.trim(),
      'Content-Type': 'application/json',
    },
    body: data && JSON.stringify(data),
    cache: 'no-store',
    redirect: 'error',
  })
  if (res.status === 403) throw localToken ? 'network' : 'key'
  if (res.status === 409) throw 'busy'
  if (!res.ok) throw 'network'
  if (stream) return res.body.pipeThrough(new TextDecoderStream())
  return res.status === 202 ? {} : res.json()
}
// Keep the installation key in the request header. Each SSE event contains one JSON line.
async function* events() {
  const stream = await request('status', null, true)
  let pending = ''
  for await (const chunk of stream) {
    const lines = (pending + chunk).split('\n')
    pending = lines.pop()
    for (const line of lines) {
      if (line.startsWith('data:')) yield JSON.parse(line.slice(5))
    }
  }
}
const wait = () => new Promise((resolve) => setTimeout(resolve, 600))
function showOutput(text = '') {
  const log = $('commands')
  const follow = log.scrollHeight - log.scrollTop - log.clientHeight < 20
  log.textContent = text
  if (follow) log.scrollTop = log.scrollHeight
}
async function watch(state) {
  logPanel.hidden = false
  status = state.step
  show(FINISH)
  showOutput(state.commands)
  for (let attempt = 0; attempt < 3; attempt++) {
    try {
      for await (state of events()) {
        showOutput(state.commands)
        if (state.step === 'ready') return show(APP)
        if (state.step === 'failed') {
          const problem = state.error
          const page = ['app', 'environment', 'frontend', 'files'].includes(problem)
            ? APP
            : ['admin', 'plugin', 'confirm'].includes(problem)
              ? ADMIN
              : DATABASE
          return show(page, problem)
        }
        if (status !== state.step) {
          status = state.step
          render()
        }
      }
    } catch {
      await wait()
    } // Air may restart before the last event.
    if (status === 'done') break
  }
  // Restart closes SSE. The setup server also serves /up, so check both endpoints.
  const probe = (url) =>
    fetch(url, { cache: 'no-store', credentials: 'omit', redirect: 'error', signal: AbortSignal.timeout(1500) })
  let online = false
  const deadline = Date.now() + 30000
  while (Date.now() < deadline) {
    await wait()
    try {
      if (!online) {
        if ((await probe('/install')).status !== 404 || !(await probe('/up')).ok) continue
        online = true
        for (const el of form.querySelectorAll('input[autocomplete=new-password],#key')) el.value = ''
        if (!state.loginURL) break
        status = 'waiting'
        render()
      }
      const home = await probe(state.loginURL)
      if (home.ok && (await home.text()).includes('id="app"')) {
        loginReady = true
        break
      }
    } catch {
      /* The backend or Vite is still starting. */
    }
  }
  if (!online && status !== 'done') return show(APP, 'network')
  if (online && state.loginURL) {
    $('login').href = state.loginURL
    $('login').hidden = false
  }
  logPanel.hidden = true
  status = online ? 'online' : 'manual'
  render()
}
document.querySelector('.theme-switch').onclick = toggleTheme
$('language').onclick = () => {
  en = !en
  render()
}
$('back').onclick = () => show(step - 1)
$('edit').onclick = () => show(DATABASE)
nav.forEach((button, i) => (button.onclick = () => show(i)))
fields.url.value = location.origin
form.oninput = () => preview(step, '')
form.onchange = (event) => {
  if (event.target.name === 'driver') {
    fields.password.value = ''
    fields.create.checked = false
    const mysql = fields.driver.value === 'mysql'
    fields.port.value = mysql ? '3306' : '5432'
    fields.user.value = mysql ? 'root' : 'postgres'
  }
  if (event.target.type === 'checkbox' || event.target.type === 'radio') render()
}
async function loadStatus(next) {
  const state = await request('status')
  production = state.production
  frontend = state.frontend
  canStartDev = state.canStartDev
  if (state.step === 'ready' || state.step === 'failed') show(next)
  else await watch(state)
}
async function submit() {
  if (step === APP) {
    await loadStatus(DATABASE)
  } else if (step === DATABASE) {
    const data = { driver: fields.driver.value }
    if (data.driver !== 'sqlite') {
      for (const key of ['host', 'port', 'database', 'user', 'password']) data[key] = fields[key].value
    }
    const result = await request('database', { ...data, create: false })
    if (result.error && !(result.error === 'db_missing' && fields.create.checked))
      return show(DATABASE, result.error)
    show(ADMIN)
  } else {
    if (!fields.confirm.checked) return show(ADMIN, 'confirm')
    if (fields.adminPassword.value !== $('repeat').value) return show(ADMIN, 'match')
    const input = { frontend, startDev: canStartDev }
    for (const el of form.querySelectorAll('input[name]')) {
      if (el.disabled || (el.type === 'radio' && !el.checked)) continue
      input[el.name] = el.type === 'checkbox' ? el.checked : el.value
    }
    await request('start', input)
    await watch({ step: 'checking' })
  }
}
async function run(action) {
  busy = true
  error = ''
  render()
  try {
    await action()
  } catch (err) {
    show(APP, typeof err === 'string' ? err : 'network')
  } finally {
    busy = false
    render()
  }
}
form.onsubmit = (event) => {
  event.preventDefault()
  if (step !== FINISH && !busy) run(submit)
}
$('remote').hidden = $('key').disabled = Boolean(localToken)
if (localToken) run(() => loadStatus(APP))
else render()
