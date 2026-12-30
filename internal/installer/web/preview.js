const paths = {
  book: 'M12 6c-3-2-7-2-10-1v14c3-1 7-1 10 1 3-2 7-2 10-1V5c-3-1-7-1-10 1v14',
  lang: 'M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0M2 12h20M12 2q-9 10 0 20 9-10 0-20',
  moon: 'M20.7 14A9 9 0 0 1 10 3.3 9 9 0 1 0 20.7 14Z',
  sun: 'M17 12a5 5 0 1 1-10 0 5 5 0 0 1 10 0M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5',
  check: 'M5 12l5 5L20 7',
  app: 'M4 3h5a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1Zm11 0h5a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1h-5a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1ZM4 14h5a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1v-5a1 1 0 0 1 1-1Zm11 0h5a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1h-5a1 1 0 0 1-1-1v-5a1 1 0 0 1 1-1Z',
  link: 'M10 13a5 5 0 0 0 7 .5l4-4a5 5 0 0 0-7-7l-2 2M14 11a5 5 0 0 0-7-.5l-4 4a5 5 0 0 0 7 7l2-2',
  slash: 'M7 7l-5 5 5 5M17 7l5 5-5 5M14 4l-4 16',
  help: 'M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0M9 9a3 3 0 1 1 5 2.3Q12 12 12 14M12 17h.01',
  right: 'M4 12h16m-7-7 7 7-7 7',
  left: 'M20 12H4m7-7-7 7 7 7',
  shield: 'M12 2 4 5v6q0 7 8 11 8-4 8-11V5ZM9 12l2 2 4-4',
  db: 'M4 6a8 3.5 0 1 1 16 0 8 3.5 0 1 1-16 0v12a8 3.5 0 0 0 16 0V6M4 12a8 3.5 0 0 0 16 0',
  user: 'M16 7a4 4 0 1 1-8 0 4 4 0 0 1 8 0M4 21v-2a6 5 0 0 1 6-5h4a6 5 0 0 1 6 5v2',
  key: 'M10 15a6 6 0 1 1 4 4l-3 3H3v-5l7-7M16.5 7.5h.01',
  lock: 'M5 10h14a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1v-9a1 1 0 0 1 1-1ZM7 10V7a5 5 0 0 1 10 0v3M12 14v3',
  eye: 'M2 12q10-16 20 0-10 16-20 0M15 12a3 3 0 1 1-6 0 3 3 0 0 1 6 0',
  closed: 'M2 2l20 20M9 5q7-2 13 7l-3 4M6 6l-4 6q6 9 14 7M10 10a3 3 0 0 0 4 4',
  hash: 'M10 3 6 21M18 3l-4 18M4 8h17M3 16h17',
  terminal: 'M4 5l7 7-7 7m9-1h7',
  copy: 'M10 9h9a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-9a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2ZM4 15H3V5a2 2 0 0 1 2-2h10v2',
  server:
    'M4 3h16a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1ZM4 14h16a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1v-5a1 1 0 0 1 1-1ZM7 6.5h.1M7 17.5h.1',
}
export const icon = (k) =>
  '<svg aria-hidden="true" class="icon" viewBox="0 0 24 24"><path d="' + paths[k] + '"/></svg>'

const slot = (id, x, y, w, size, color = '#233772', klass = '', anchor = 'start') =>
  `<text x="${x}" y="${y}" font-size="${size}" fill="${color}" class="${klass}" text-anchor="${anchor}" data-key="${id}" data-limit="${w}"></text>`
const navy = 'var(--preview-ink,#192946)',
  gray = 'var(--preview-muted,#7788a3)',
  blue = 'var(--preview-blue,#425bec)',
  light = 'var(--preview-line,#e9eef6)'
const many = (n, fn) => Array.from({ length: n }, (_, i) => fn(i)).join('')
const rect = (x, y, w, h, r, fill, stroke = 'none') =>
  `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${r}" fill="${fill}" stroke="${stroke}"/>`
const path = (d, f = 'none', s = 'none', w = 1) =>
  `<path d="${d}" stroke="${s}" stroke-width="${w}" fill="${f}" stroke-linecap="round" stroke-linejoin="round"/>`
const dot = (x, y, r, c) => `<circle cx="${x}" cy="${y}" r="${r}" fill="${c}"/>`
const textAt = (str, x, y, sz = 12, c = gray, k = '', a = 'start') =>
  `<text x="${x}" y="${y}" font-size="${sz}" fill="${c}" class="${k}" text-anchor="${a}">${str}</text>`
const glyph = (k, x, y, r = 15, c = gray) =>
  `<g transform="translate(${x} ${y}) scale(${r / 24})">${path(paths[k] || k, 'none', c, 1.8)}</g>`
const grad = (id, cols) =>
  `<linearGradient id="${id}" x1="0" x2="0" y1="0" y2="1">${cols.map((k, i) => `<stop offset="${i / (cols.length - 1)}" stop-color="${k}"/>`).join('')}</linearGradient>`
function banner() {
  let seed = 45
  const rnd = () => (seed = (seed * 16807) % 2147483647) / 2147483647
  function mountain(points, fill, amp, trees = 0) {
    let d = 'M0 126'
    for (let j = 1; j < points.length; j++) {
      const [x, y] = points[j - 1],
        [x1, y1] = points[j]
      for (let a = x; a < x1; a += 1.6) {
        const py = y + ((y1 - y) * (a - x)) / (x1 - x) + amp * (rnd() - 0.5)
        d += 'L' + a.toFixed(1) + ' ' + py.toFixed(1)
        if (trees && a > 239 && rnd() > 0.28)
          d += 'l.8 -' + (rnd() * trees * (1 - Math.abs(a - 356) / 356)).toFixed(1) + ' .7 ' + trees
      }
    }
    return path(d + 'L356 126Z', fill)
  }
  return `<g transform="translate(0 37)">
 ${rect(0, 0, 356, 165, 0, 'url(#sky)')}
 ${dot(242, 82, 37, 'url(#sunbeam)')}${dot(242, 82, 13, 'var(--preview-moon,#fffdf1)')}
 <g class="nightOnly">${many(46, (i) => dot(9 + ((i * 71) % 345), 3 + ((i * 39) % 82), i % 6 === 0 ? 0.88 : 0.48, i % 3 === 0 ? '#ffffff' : '#b9d7ff'))}</g><g class="dayOnly" opacity=".69">${path('M30 82 Q61 76 84 77Q98 72 104 75Q116 60 133 71Q140 65 150 75Q182 75 196 79Z', '#fff')}
 ${path('M258 61Q289 58 291 55Q301 48 310 54Q318 43 336 53L356 54V61Z', '#fff')}</g>
 ${mountain(
   [
     [0, 66],
     [82, 88],
     [153, 100],
     [187, 83],
     [202, 91],
     [219, 87],
     [251, 101],
     [283, 86],
     [307, 96],
     [356, 82],
   ],
   'var(--preview-summit,#bdcdef)',
   2,
 )}
 ${mountain(
   [
     [0, 78],
     [61, 80],
     [112, 96],
     [147, 92],
     [170, 99],
     [187, 98],
     [225, 112],
     [290, 109],
     [356, 86],
   ],
   'url(#mountain)',
   1.9,
 )}
 ${mountain(
   [
     [0, 100],
     [98, 101],
     [172, 114],
     [217, 111],
     [239, 107],
     [255, 109],
     [294, 93],
     [306, 89],
     [323, 88],
     [356, 66],
   ],
   'var(--preview-ridge,#789bda)',
   1.6,
   2,
 )}
 ${mountain(
   [
     [0, 83],
     [68, 87],
     [90, 92],
     [115, 93],
     [137, 100],
     [167, 105],
     [196, 116],
     [222, 123],
     [356, 126],
   ],
   'var(--preview-crag,#577fc7)',
   2,
 )}
 ${rect(0, 121, 356, 44, 0, 'url(#water)')}
 ${many(76, (i) => path('M' + rnd() * 356 + ' ' + (122 + rnd() * 41) + 'h' + rnd() * 20, 'none', '#f9fcff77', 0.6))}
 ${many(20, (i) => path('M' + (227 + rnd() * 18) + ' ' + (122 + rnd() * 33) + 'h' + rnd() * 19, 'none', '#fff9e6aa', 0.8))}
 ${mountain(
   [
     [0, 130],
     [230, 126],
     [266, 119],
     [286, 117],
     [310, 107],
     [330, 103],
     [356, 86],
   ],
   'url(#pines)',
   1.4,
   6,
 )}
 ${path('M0 104L73 113L107 123L134 126L151 128L86 129L0 138Z', 'var(--preview-coast,#395f9d)')}
 <g class="drift">
 ${path('M264 138l21-1-4 4h-13Z', '#2b508d')}
 ${path('M275 115V138', 'none', '#466297', 0.9)}
 ${path('M274 116L264 136H274ZM276 120L283 135H276Z', '#fff')}
 ${path('M265 143h18m-15 2h10m-6 2h5', 'none', '#fff', 0.8)}
 </g>
 <g class="dayOnly" opacity=".88">${path('M160 65q4-1 6 2q1-4 6-5M179 55q3 0 4 2q1-3 4-3M192 64q2 0 3 2q1-3 4-3', 'none', '#456190', 1.2)}</g>
 ${path('M0 130Q94 127 153 151L195 158L144 160L0 165Z', 'var(--preview-woods,#416897)')}
 ${many(37, (i) => {
   const x = i * 4,
     s = (1 - x / 160) * (0.3 + rnd() * 0.6)
   return `<g transform="translate(${x} ${137 + x * 0.17}) scale(${s})">${path('M0-47l-6 16 3-1-7 14 5-2-8 16L-2-6v8h4v-8l10 2-7-16 4 2-6-14 3 1Z', 'var(--preview-tree,#234c85)')}</g>`
 })}
 ${path('M0 123Q109 146 134 154L180 165H0Z', 'var(--preview-tree,#234c85)')}
 </g>`
}
function sceneArt(n) {
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 38.84 362 573.7" preserveAspectRatio="none" aria-hidden="true">
 <defs>
 ${grad('sky', ['var(--preview-zenith,#eff6ff)', 'var(--preview-sky,#c5e2ff)', 'var(--preview-haze,#fee7da)', 'var(--preview-dusk,#fffaf1)'])}
 ${grad('water', ['var(--preview-surf,#f1f1fe)', 'var(--preview-wave,#9fc6fa)', 'var(--preview-lake,#6f9ee6)'])}
 ${grad('mountain', ['var(--preview-hills,#87a6df)', 'var(--preview-mist,#ccdfff)'])}
 ${grad('pines', ['var(--preview-pine,#416aa7)', 'var(--preview-pines,#6f91c6)'])}
 ${grad('areaFill', ['var(--preview-plot,#cbd8ff)', 'var(--preview-fade,#fefeff)'])}
 <radialGradient id="sunbeam"><stop stop-color="#fffceb"/><stop offset="1" stop-color="#fff7e1" stop-opacity="0"/></radialGradient>
 <clipPath id="sides"><rect width="356" height="538" rx="16"/></clipPath>
 </defs>
 <g transform="translate(-39 55) rotate(7 164 268)"><rect width="356" height="538" rx="16" fill="#fff" class="paperShadow"/><g class="webpage">
 ${rect(0, 0, 356, 538, 16, 'var(--preview-page,white)', 'var(--preview-edge,#d7e1f1)')}
 <g clip-path="url(#sides)">
 ${rect(0, 0, 356, 37, 0, 'var(--preview-chrome,#f9fbff)')}
 ${['#f98881', '#ffcb60', '#56c899'].map((c, i) => dot(34 + i * 12, 19, 4, c)).join('')}
 ${rect(78, 7, 238, 23, 7, 'var(--preview-address,#edf1f8)')}
 ${glyph('lang', 88, 12, 12, 'var(--preview-tool,#7789a8)')}
 ${slot('api', 106, 22.5, 201, 12, 'var(--preview-url,#556481)', 'address')}
 ${many(3, (i) => dot(328 + i * 4, 19, 1.2, gray))}
 ${banner()}
 <image href="/install/logo.png" x="49" y="51" width="29" height="29"/>
 ${slot('app', 83, 72, 174, 17.4, navy, 'bold')}
 ${glyph('app', 266, 57, 16, navy)}
 ${glyph('M18 9a6 6 0 0 0-12 0c0 7-3 7-3 9h18c0-2-3-2-3-9M10 21h4', 293, 56, 17, navy)}
 ${dot(307, 58, 2.6, blue)}
 ${[overview, dbScreen, signin, overview][n](n)}
 </g></g></g></svg>`
}
function lineRow(y, label, key, ic) {
  return (
    glyph(ic, 80, y - 12, 15, 'var(--preview-ico,#8293ac)') +
    textAt(label, 103, y, 12.8, gray) +
    slot(key, 330, y, 147, 13, navy, '', 'end')
  )
}
function overview(n) {
  const curve =
    'M66 354C80 347 82 323 99 331S119 350 132 331S154 294 169 307S187 310 202 293S225 312 243 302S258 273 276 281S293 306 308 282Q321 265 332 267'
  return `${textAt(t('访问趋势 · 示例', 'Traffic · Sample'), 66, 235, 14, navy, 'bold')}
 ${textAt(t('近 7 天', '7 days'), 313, 235, 11, gray, '', 'end')}${path('M320 230l4 4 4-4', 'none', gray, 1.2)}
 ${textAt('12,846', 66, 268, 25, navy, 'stats')}
 ${textAt('↗ 18.6%', 154, 265, 11, 'var(--preview-trend,#169c7d)', 'bold')}
 ${many(3, (i) => path('M67 ' + (303 + i * 31) + 'H332', 'none', light, 0.85))}
 <g class="chartshow">
 ${path(curve + 'V366H66Z', 'url(#areaFill)')}
 ${path('M66 350Q91 333 109 349T145 348T179 333T216 342T252 329T294 328T332 318', 'none', 'var(--preview-second,#a5b9f2)', 1.5)}
 ${path(curve, 'none', blue, 2.25)}
 ${dot(276, 281, 6, 'var(--preview-point,#d8e0ff)')}${dot(276, 281, 4, blue)}${dot(276, 281, 2.1, '#fff')}
 </g>
 ${many(7, (i) => textAt(t('一二三四五六日'[i], ['M', 'T', 'W', 'T', 'F', 'S', 'S'][i]), 78 + i * 41, 386, 11, gray, '', 'middle'))}
 ${path('M72 405H332', 'none', light)}
 ${textAt(n === 3 ? t('工作台', 'Workspace') : t('应用信息', 'Application'), 76, 434, 14, navy, 'bold')}
 ${n === 3 ? slot('state', 330, 434, 126, 12, blue, '', 'end') : ''}
 ${n === 3 ? lineRow(470, t('数据库', 'Database'), 'resultDB', 'db') + lineRow(504, t('管理员', 'Admin'), 'account', 'user') : lineRow(470, t('后端地址', 'Server'), 'endpoint', 'server') + lineRow(504, t('接口前缀', 'API prefix'), 'basePath', 'slash')}
 `
}
function dbScreen() {
  const rows = ['admin_users', 'admin_roles', 'admin_menus']
  return `${glyph('db', 65, 219, 21, blue)}${slot('database', 94, 236, 144, 17, navy, 'bold')}${slot('driver', 330, 235, 84, 12, blue, '', 'end')}
 ${lineRow(272, t('地址', 'Host'), 'server', 'server')}${lineRow(300, t('用户', 'User'), 'dbUser', 'user')}
 ${lineRow(328, t('选项', 'Options'), 'dbOptions', 'lock')}
 ${path('M72 350H330', 'none', light)}
 ${textAt(t('数据表预览', 'Table preview'), 76, 382, 14, navy, 'bold')}
 ${textAt(t('表名', 'Table'), 81, 411, 11.5)}${textAt(t('用途', 'Description'), 329, 411, 11.5, gray, '', 'end')}
 ${rows
   .map((str, i) => {
     const y = 440 + i * 32
     return (
       path('M78 ' + (y - 19) + 'H332', 'none', light, 0.7) +
       glyph('M3 4h18v16H3ZM3 10h18M9 10v10', 80, y - 12, 15, blue) +
       textAt(str, 103, y, 12.4, navy) +
       textAt(t(['管理员', '角色', '菜单'], ['Users', 'Roles', 'Menus'])[i], 329, y, 12, gray, '', 'end')
     )
   })
   .join('')}
 `
}
function signin() {
  return `<g class="softin">
 ${textAt(t('欢迎回来', 'Welcome back'), 77, 248, 21, navy, 'bold')}
 ${slot('role', 78, 272, 242, 12.5, gray)}
 ${rect(76, 297, 251, 41, 7, 'var(--field)', 'var(--preview-fieldBorder,#dce4f3)')}${glyph('user', 88, 309, 17)}
 ${slot('account', 115, 322, 191, 14, navy)}
 ${rect(76, 352, 251, 41, 7, 'var(--field)', 'var(--preview-fieldBorder,#dce4f3)')}${glyph('lock', 88, 364, 17)}
 ${slot('passState', 115, 377, 170, 13, gray)}${glyph('eye', 296, 364, 17)}
 ${rect(76, 419, 251, 41, 7, '#425bee')}
 ${textAt(t('登 录', 'Sign in'), 201, 445, 14, '#ffffff', 'bold', 'middle')}
 ${slot('initState', 202, 499, 226, 12.3, gray, '', 'middle')}
 </g>`
}

const visual = document.querySelector('.visual')
const fields = document.querySelector('form').elements
const compactScreen = matchMedia('(max-width:980px)')
const t = (zh, en) => (document.documentElement.lang === 'en' ? en : zh)
let view

function fitDrawing() {
  const holder = compactScreen.matches
    ? document.querySelector('fieldset:not([hidden]) .thumb')
    : document.querySelector('.wrap')
  if (holder && visual.parentElement !== holder) holder.append(visual)
  visual.hidden = !holder
  visual.tabIndex = compactScreen.matches ? 0 : -1
  visual.setAttribute('role', compactScreen.matches ? 'button' : 'img')
  visual.setAttribute(
    'aria-label',
    compactScreen.matches
      ? t('放大预览', 'Enlarge preview')
      : t('实时配置插画', 'Live configuration illustration'),
  )
}
compactScreen.addEventListener('change', fitDrawing)

// Only trusted illustration templates go into the SVG. User values are text nodes.
export function preview(step, status) {
  const key = step + document.documentElement.lang
  if (view !== key) {
    const previous = view
    view = key
    fitDrawing()
    const scene = document.createElement('div')
    scene.className = 'scene'
    scene.innerHTML = sceneArt(step)
    visual.replaceChildren(scene)
    if (previous && previous[0] !== String(step) && !matchMedia('(prefers-reduced-motion: reduce)').matches) {
      const angle = Number(previous[0]) < step ? 36 : -36
      scene.animate(
        [
          { transform: 'perspective(1000px) rotateY(' + angle + 'deg) translateX(-14%)', opacity: 0 },
          { transform: 'none', opacity: 1 },
        ],
        { duration: 425, easing: 'cubic-bezier(.16,.8,.35,1)' },
      )
    }
  }
  const v = (k) => fields.namedItem(k).value.trim()
  const sqlite = v('driver') === 'sqlite'
  const driver = sqlite ? 'SQLite' : v('driver') === 'postgres' ? 'PostgreSQL' : 'MySQL'
  const database = sqlite ? 'catchadmin.sqlite' : v('database')
  let api = '',
    endpoint = ''
  try {
    const u = new URL(v('url'))
    if (['http:', 'https:'].includes(u.protocol)) {
      endpoint = u.host + u.pathname.replace(/\/+$/, '')
      api = u.protocol + '//' + endpoint + '/' + v('prefix').replace(/^\/+/, '').split(/[?#]/)[0]
    }
  } catch {}
  let host = v('host').split(/[?#]/)[0].split('@').pop()
  if (host.includes(':') && !host.startsWith('[')) host = '[' + host + ']'
  const info = {
    endpoint,
    basePath: v('prefix').split(/[?#]/)[0],
    state: status,
    app: v('name'),
    api: api || t('等待服务地址', 'Server URL'),
    dbOptions: sqlite ? t('本地文件 · 自动创建', 'Local file · Auto-create') : [
      fields.password.value ? t('已设密码', 'Password set') : t('未设密码', 'No password'),
      fields.create.checked ? t('自动建库', 'Auto-create') : t('手动建库', 'Manual'),
    ].join(' · '),
    initState: fields.confirm.checked ? t('已确认初始化', 'Confirmed') : t('待确认初始化', 'Not confirmed'),
    driver,
    database,
    server: sqlite ? 'storage/database/' : host + (v('port') ? ':' + v('port') : ''),
    dbUser: !sqlite && v('user') ? '@' + v('user') : '',
    account: v('username'),
    role: t('超级管理员', 'Super admin'),
    passState: !fields.adminPassword.value
      ? t('待设置密码', 'Set password')
      : !document.getElementById('repeat').value
        ? t('待确认密码', 'Confirm password')
        : fields.adminPassword.value === document.getElementById('repeat').value
          ? t('密码已确认', 'Confirmed')
          : t('密码不一致', 'Mismatch'),
    resultDB: driver + ' · ' + database,
  }
  for (const node of visual.querySelectorAll('[data-key]')) {
    const key = node.dataset.key
    let text = info[key] || '—'
    if (node.getAttribute('aria-label') === text) continue
    node.setAttribute('aria-label', text)
    node.removeAttribute('textLength')
    node.textContent = text
    const width = Number(node.dataset.limit),
      size = node.getComputedTextLength()
    if (size > width) {
      if (size > width * 1.23) {
        const letters = [...text],
          num = Math.max(4, Math.floor((letters.length * width) / size) - 2)
        node.textContent =
          letters.slice(0, Math.ceil(num * 0.52)).join('') + '…' + letters.slice(-Math.floor(num * 0.48)).join('')
      }
      if (node.getComputedTextLength() > width) {
        node.setAttribute('textLength', width)
        node.setAttribute('lengthAdjust', 'spacingAndGlyphs')
      }
    }
  }
  visual.title = Array.from(visual.querySelectorAll('[data-key]'), (e) => e.getAttribute('aria-label')).join('\n')
}
visual.onclick = () => {
  if (!compactScreen.matches) return
  const dialog = document.createElement('dialog')
  dialog.className = 'enlarged'
  dialog.setAttribute('aria-label', t('配置预览', 'Configuration preview'))
  const content = visual.querySelector('.scene').cloneNode(true)
  dialog.append(content)
  const close = document.createElement('button')
  close.type = 'button'
  close.textContent = t('关闭', 'Close')
  dialog.append(close)
  dialog.onclick = () => dialog.close()
  dialog.onclose = () => dialog.remove()
  document.body.append(dialog)
  dialog.showModal()
}
visual.onkeydown = (e) => {
  if (e.key === 'Enter' || e.key === ' ') {
    e.preventDefault()
    visual.click()
  }
}
