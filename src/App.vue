<script setup>
import { TosAppShell } from 'tos-app-ui-kit'
import { version } from '../package.json'
import Feedback from './Feedback.vue'
import { ref, shallowRef, computed, watch, onMounted } from 'vue'
import {
  Archive,
  FolderOpen,
  Folder,
  FolderSearch,
  FolderOutput,
  File,
  FileImage,
  FileText,
  FileArchive,
  FolderInput,
  Search,
  Download,
  X,
  Clock,
  HelpCircle,
  CheckCircle,
  ChevronRight,
  ChevronDown,
  KeyRound,
  ArrowRight,
  Activity,
  ShieldCheck,
  Boxes,
  Eye,
  PanelLeft,
  History,
} from '@lucide/vue'
import Monitors from './Monitors.vue'
import Picker from './Picker.vue'
import Modal from './Modal.vue'
import { api, actionNames, base, bytes, kind, stem, tree, clock } from './data'
const tabs = [
  { id: 'browse', name: '浏览与提取', icon: FolderOpen },
  { id: 'create', name: '创建压缩包', icon: Archive },
  { id: 'watch', name: '目录监控', icon: Activity },
]
const tab = ref('browse'),
  picker = ref(),
  drawer = ref(''),
  modal = ref(''),
  dirField = ref(''),
  dir = ref(''),
  dev = ref(false),
  denied = ref(false)
const busy = ref(''),
  jobID = ref(''),
  error = ref(''),
  notice = ref(''),
  output = ref('')
const catalogs = shallowRef([]),
  cross = ref(false),
  settings = ref(new Map()),
  editing = ref([])
const term = ref(''),
  type = ref(''),
  expanded = ref(new Set()),
  selected = ref(new Set()),
  limit = ref(300)
const preview = ref({}),
  verified = ref(null)
const parent = ref(''),
  packName = ref(''),
  pack = ref([]),
  format = ref('zip'),
  password = ref(''),
  confirmPass = ref(''),
  part = ref(0),
  compression = ref(''),
  verifyPack = ref(false),
  dictionary = ref(0),
  threads = ref(2),
  nonSolid = ref(false)
const supportsEncryption = computed(() => ['zip', '7z'].includes(format.value))
const unicodeZip = computed(() => format.value === 'zip' && /[^\x20-\x7e]/.test(password.value))
const threaded = computed(
  () => supportsEncryption.value && !unicodeZip.value && compression.value !== 'store',
)
const lzma = computed(() => threaded.value && format.value === '7z')
const incompatible = computed(
  () => !supportsEncryption.value && !!(password.value || confirmPass.value || part.value),
)
const modes = computed(() => {
  switch (format.value) {
    case 'tar':
      return []
    case 'tar.xz':
      return [
        ['1', '1 MiB'],
        ['4', '4 MiB'],
        ['', '8 MiB（默认）'],
        ['16', '16 MiB'],
      ]
    case 'tar.zst':
      return [
        ['fast', '快速'],
        ['', '标准'],
        ['better', '高'],
        ['best', '最高'],
      ]
    default: {
      const list = [['', '标准']]
      if (supportsEncryption.value) list.push(['store', '仅存储'])
      if (!unicodeZip.value)
        for (let i = 1; i <= 9; i++)
          list.push([String(i), String(i) + (i === 1 ? ' · 最快' : i === 9 ? ' · 最高' : '')])
      return list
    }
  }
})
const modeLabel = computed(() => (format.value === 'tar.xz' ? '字典大小' : '压缩等级'))
watch(format, () => {
  compression.value = ''
  dictionary.value = 0
  threads.value = 2
  nonSolid.value = false
})
const packSummary = computed(() =>
  [
    modes.value.find(([key]) => key === compression.value)?.[1],
    lzma.value && dictionary.value > 0 && dictionary.value + ' MiB',
    lzma.value && nonSolid.value && '非固实',
    threaded.value && threads.value !== 2 && threads.value + ' 线程',
    supportsEncryption.value && (password.value ? 'AES-256' : '未加密'),
    supportsEncryption.value && part.value > 0 && '分卷 ' + part.value + ' MiB',
    verifyPack.value && '校验内容',
  ]
    .filter(Boolean)
    .join(' · '),
)
function clearProtectedOptions() {
  password.value = confirmPass.value = ''
  part.value = 0
}
const invalidLevel = computed(() => unicodeZip.value && !['', 'store'].includes(compression.value))
const extractName = ref(''),
  inputs = ref([]),
  group = ref(true),
  strip = ref(true),
  conflict = ref('rename')
const plans = shallowRef(null),
  resultPlans = shallowRef(null),
  mappingLimit = ref(300)
const tasks = ref({ watches: [], jobs: [] }),
  watchSource = ref(''),
  watchMode = ref('archive'),
  includeExisting = ref(false),
  interval = ref(60),
  quota = ref(10)
const encodings = [
  ['auto', '自动识别'],
  ['gb18030', '简体中文 GB18030'],
  ['big5', '繁体中文 Big5'],
  ['utf-8', 'UTF-8'],
  ['shift-jis', '日文 Shift JIS'],
  ['cp437', 'CP437'],
]
const isZip = (p) => /\.zip(\.001)?$/i.test(p)
const opts = (p) => settings.value.get(p) || { encoding: 'auto', password: '' }
const active = computed(() => (!cross.value && catalogs.value[0]?.path) || '')
const added = computed(() => new Set(pack.value.map((f) => f.path)))
const trees = computed(() => new Map(catalogs.value.map((c) => [c.path, tree(c)])))
const failures = computed(() => catalogs.value.filter((c) => c.error))
const flat = computed(() => cross.value || !!term.value.trim() || !!type.value)
const leaves = computed(() => [...trees.value.values()].flatMap((t) => t.leaves))
const matched = computed(() => {
  const query = term.value.trim().toLowerCase()
  return leaves.value.filter(
    (f) =>
      f.path.toLowerCase().includes(query) && (!type.value || (type.value === kind(f.path) && !f.dir)),
  )
})
const chosen = computed(() => leaves.value.filter((f) => selected.value.has(f.id)))
const totalSize = (a) => bytes(a.reduce((n, f) => n + f.size, 0))
const rows = computed(() => {
  if (flat.value) return matched.value
  const items = []
  function add(nodes) {
    for (const n of nodes) {
      items.push(n)
      if (expanded.value.has(n.id)) add(n.children)
    }
  }
  for (const t of trees.value.values()) add(t.roots)
  return items
})
const itemsFor = (f) => trees.value.get(f.archive).leaves.slice(f.start, f.end)
function mark(items, yes) {
  for (const f of items) selected.value[yes ? 'add' : 'delete'](f.id)
}
function count(items) {
  return items.reduce((n, f) => n + Number(selected.value.has(f.id)), 0)
}
function sources(items) {
  const signs = new Map(catalogs.value.map((c) => [c.path, c.stamp]))
  const result = new Map()
  for (const f of items) {
    if (!result.has(f.archive))
      result.set(f.archive, { path: f.archive, stamp: signs.get(f.archive), items: [] })
    result.get(f.archive).items.push(f.path)
  }
  return [...result.values()]
}
const configured = (arr) => arr.map((s) => ({ ...s, ...opts(s.path) }))
const mapped = computed(() =>
  (resultPlans.value || plans.value || []).flatMap((s) =>
    s.error ? [] : (s.entries || []).map((e) => ({ ...e, source: s.path })),
  ),
)
const usable = computed(() => mapped.value.filter((e) => e.target))
const monitored = computed(() => tasks.value.watches.filter((w) => !w.stopped).length)
watch([term, type], () => (limit.value = 300))

function resetMessages() {
  error.value = ''
  notice.value = ''
  output.value = ''
}
function close() {
  modal.value = ''
  error.value = ''
  if (preview.value.url) URL.revokeObjectURL(preview.value.url)
  preview.value = {}
  editing.value = []
}
function switchTab(to) {
  resetMessages()
  tab.value = to
  drawer.value = ''
  if (to === 'watch') refresh()
}
function setDir(p) {
  if (dirField.value === 'source') watchSource.value = p
  else parent.value = p
  dirField.value = ''
}
function selectFile(f) {
  if (tab.value === 'browse') inspect([f])
  else if (!added.value.has(f.path)) {
    pack.value.push({ ...f, alias: f.name })
    resetMessages()
  }
}
function goOutput(p) {
  close()
  switchTab('browse')
  catalogs.value = []
  selected.value.clear()
  drawer.value = 'show'
  picker.value.go(p)
}
window.addEventListener('denied', () => {
  denied.value = true
  close()
  password.value = ''
  confirmPass.value = ''
  settings.value.clear()
  catalogs.value = []
  tasks.value = { watches: [], jobs: [] }
})
async function refresh() {
  if (denied.value) return
  try {
    tasks.value = await api('tasks')
  } catch (e) {
    error.value = e.message
  }
}
onMounted(() => {
  refresh()
  setInterval(() => {
    if (!document.hidden && (tab.value === 'watch' || modal.value === 'tasks')) refresh()
  }, 3500)
})
async function command(name, data) {
  try {
    await api(name, data)
    await refresh()
  } catch (e) {
    error.value = e.message
  }
}
async function run(action, input, finish) {
  if (busy.value) return
  resetMessages()
  busy.value = actionNames[action]
  try {
    const id = await api('run', { action, input })
    jobID.value = id
    let poll = 250
    while (!denied.value) {
      const s = await api('status', { id })
      if (action === 'inspect' && s.error === '已取消') return
      if (s.error) throw Error(s.error)
      if (s.done) break
      busy.value = s.message || actionNames[action]
      await new Promise((r) => setTimeout(r, poll))
      poll = Math.min(2000, poll + 250)
    }
    if (denied.value) return
    jobID.value = ''
    const result = await api('result', { id })
    api('release', { id }).catch(() => {})
    await finish(result)
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
    jobID.value = ''
  }
}
function inspect(files, multi = false, overrides) {
  drawer.value = 'hide'
  const sources = overrides || configured(files.map((f) => ({ path: f.path })))
  run('inspect', { sources }, (res) => {
    if (overrides) saveSettings(overrides)
    else {
      term.value = ''
      type.value = ''
    }
    selected.value.clear()
    expanded.value.clear()
    limit.value = 300
    cross.value = multi
    catalogs.value = res
    if (!multi) for (const f of trees.value.get(active.value).roots) if (f.dir) expanded.value.add(f.id)
  })
}
function editSettings(arr) {
  editing.value = arr.map((f) => ({ path: f.path, ...opts(f.path) }))
}
function saveSettings(items) {
  for (const { path, encoding, password } of items) settings.value.set(path, { encoding, password })
}
function applySettings() {
  const changes = editing.value
  editing.value = []
  if (modal.value === 'extract') {
    saveSettings(changes)
    plans.value = null
  } else inspect(catalogs.value, cross.value, changes)
}
function recode(select) {
  const path = active.value
  const encoding = select.value
  select.value = opts(path).encoding
  inspect(catalogs.value, false, [{ path, ...opts(path), encoding }])
}
function previewSize(f) {
  if (f.size > 12 * 1024 ** 2) return ''
  if (kind(f.name) === '图片') return 'full'
  if (kind(f.name) === '文本') return f.size <= 512 ? 'short' : 'full'
  return ''
}
function open(f) {
  if (f.dir) {
    expanded.value[expanded.value.has(f.id) ? 'delete' : 'add'](f.id)
    return
  }
  preview.value = { f }
  modal.value = 'preview'
  if (!previewSize(f)) return
  run('preview', { sources: configured(sources([f])) }, async ({ blob }) => {
    if (kind(f.name) === '图片') preview.value.url = URL.createObjectURL(blob)
    else {
      const data = await blob.slice(0, 262144).arrayBuffer()
      try {
        preview.value.text = new TextDecoder('utf-8', { fatal: true }).decode(data, {
          stream: blob.size > 262144,
        })
      } catch {
        preview.value.text = new TextDecoder('gb18030').decode(data)
      }
      preview.value.truncated = blob.size > 262144
    }
  })
}
function download(items) {
  run('download', { sources: configured(sources(items)) }, ({ blob, name }) => {
    const url = URL.createObjectURL(blob),
      a = document.createElement('a')
    a.href = url
    a.download = name
    a.click()
    setTimeout(() => URL.revokeObjectURL(url), 60000)
  })
}
function startExtract(arr) {
  resetMessages()
  close()
  inputs.value = arr
  plans.value = null
  resultPlans.value = null
  group.value = arr.length > 1
  extractName.value = (arr.length === 1 ? stem(arr[0].path) : '批量') + '-提取'
  if (!parent.value) parent.value = arr[0].path.split('/').slice(0, -1).join('/')
  modal.value = 'extract'
}
const extractInput = () => ({
  parent: parent.value,
  name: extractName.value,
  group: group.value,
  strip: strip.value,
  conflict: conflict.value,
  sources: configured(inputs.value),
})
function recover() {
  const previous = verified.value.recovery
  // A generated snapshot is UTF-8, with the encoding bound to its digest.
  settings.value.delete(previous.path)
  const folder = previous.path.split('/').slice(0, -2).join('/')
  startExtract([previous])
  parent.value = folder
  extractName.value = verified.value.root + '-找回'
  strip.value = true
}
function plan() {
  run('plan', extractInput(), (res) => {
    plans.value = res
    mappingLimit.value = 300
  })
}
function extract() {
  const arg = extractInput()
  const allowed = new Map(plans.value.filter((s) => !s.error).map((s) => [s.path, s]))
  arg.sources = arg.sources
    .filter((s) => allowed.has(s.path))
    .map((s) => ({ ...s, stamp: allowed.get(s.path).stamp, token: allowed.get(s.path).token }))
  run('extract', arg, (res) => {
    resultPlans.value = [...res, ...plans.value.filter((s) => s.error)]
    picker.value.go(dir.value)
  })
}
function create() {
  const arg = {
    sources: pack.value.map(({ path, alias }) => ({ path, alias })),
    name: packName.value,
    format: format.value,
    compression: compression.value,
    dictionary: lzma.value ? dictionary.value : 0,
    threads: threaded.value ? threads.value : 0,
    nonsolid: lzma.value && nonSolid.value,
    verify: verifyPack.value,
    password: password.value,
    parent: parent.value,
    volumebytes: part.value * 1024 ** 2,
  }
  run('create', arg, (res) => {
    password.value = ''
    confirmPass.value = ''
    output.value = arg.parent + '/' + arg.name
    notice.value = '已生成 ' + res.length + ' 个文件'
    picker.value.go(dir.value)
  })
}
function newWatch() {
  resetMessages()
  watchMode.value = 'archive'
  includeExisting.value = false
  modal.value = 'watch'
}
async function startWatch() {
  resetMessages()
  busy.value = '正在开启监控'
  try {
    await api('watch', {
      watch: {
        mode: watchMode.value,
        includeExisting: watchMode.value === 'extract' && includeExisting.value,
        source: watchSource.value,
        parent: parent.value,
        interval: interval.value,
        limit: quota.value,
      },
    })
    await refresh()
    close()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}
function verify(p) {
  run('verify', { sources: [{ path: p }] }, (res) => {
    verified.value = res
    modal.value = 'report'
  })
}
</script>
<template>
  <TosAppShell title="归档工坊" scroll="hidden">
    <template #icon><img src="/icon.svg" width="20" height="20" alt="" /></template>
    <template #header-extra v-if="dev">本地测试</template>
    <div v-if="denied" class="empty">
      <ShieldCheck />
      <h2>请从 TOS 桌面重新打开应用</h2>
      <p>检查登录状态，以及管理员是否已授予应用访问权限。</p>
      <a href="">重新连接</a>
    </div>
    <div v-else class="shell">
      <header class="top">
        <button
          class="icon quiet smallnav"
          v-if="tab !== 'watch'"
          :aria-expanded="drawer !== 'hide'"
          :title="drawer === 'hide' ? '显示文件列表' : '收起文件列表'"
          @click="drawer = drawer === 'hide' ? 'show' : 'hide'"
        >
          <PanelLeft />
        </button>
        <nav>
          <button
            v-for="t in tabs"
            :key="t.id"
            :disabled="!!busy"
            :class="{ current: tab === t.id }"
            @click="switchTab(t.id)"
          >
            <component :is="t.icon" />{{ t.name
            }}<i v-if="t.id === 'watch' && monitored">{{ monitored }}</i>
          </button>
        </nav>
        <div class="grow"></div>
        <button
          class="quiet tasks"
          title="任务"
          :disabled="!!busy"
          @click="
            () => {
              modal = 'tasks'
              refresh()
            }
          "
        >
          <Clock /><span>任务</span>
        </button>
        <button
          class="icon quiet"
          :disabled="!!busy"
          @click="modal = 'help'"
          aria-label="帮助"
          title="帮助"
        >
          <HelpCircle />
        </button>
      </header>
      <div class="workspace" :class="{ fold: drawer === 'hide' }">
        <aside v-show="tab !== 'watch'">
          <Picker
            ref="picker"
            :mode="tab === 'create' ? 'create' : 'browse'"
            :current="active"
            :added="added"
            :locked="!!busy"
            @dev="dev = $event"
            @dir="dir = $event"
            @select="selectFile"
            @batch="startExtract($event.map((f) => ({ path: f.path })))"
            @search="inspect($event, true)"
          />
        </aside>
        <div class="viewer">
          <Feedback
            v-if="!modal"
            :busy="busy"
            :id="jobID"
            :error="error"
            @cancel="command('cancel', { id: jobID })"
            @dismiss="error = ''"
          />
          <div v-if="notice" class="banner">
            <CheckCircle />{{ notice }}<button class="link" @click="goOutput(output)">打开目录</button
            ><button class="icon quiet" @click="resetMessages"><X /></button>
          </div>
          <section v-if="tab === 'browse'" :key="active" :inert="!!busy && !modal">
            <div v-if="!catalogs.length" v-show="!busy || !!modal" class="empty">
              <FolderSearch />
              <h2>选择压缩包</h2>
              <p>点文件名浏览，勾选多个包可批量解压。</p>
            </div>
            <template v-else>
              <div class="titlebar">
                <div class="heading grow">
                  <h1 :title="active">
                    <Boxes v-if="cross" /><FileArchive v-else /><span class="crop">{{
                      cross ? '跨包搜索' : base(active)
                    }}</span>
                  </h1>
                  <p class="crop">
                    {{ cross ? catalogs.length + ' 个包 · ' : '' }}{{ leaves.length }} 项 ·
                    {{ totalSize(leaves) }}
                  </p>
                </div>
                <select
                  v-if="!cross && isZip(active)"
                  aria-label="ZIP 文件名编码"
                  :disabled="!!busy"
                  :value="opts(active).encoding"
                  @change="recode($event.target)"
                >
                  <option v-for="[k, v] in encodings" :value="k">
                    {{ k === 'auto' ? '编码 · 自动' : v }}
                  </option>
                </select>
                <button :disabled="!!busy" @click="editSettings(catalogs)">
                  <KeyRound />{{ cross ? '密码与编码' : '密码' }}
                </button>
                <button
                  v-if="base(active).startsWith('snapshot-')"
                  :disabled="!!busy"
                  @click="verify(active)"
                >
                  <ShieldCheck />核验快照
                </button>
              </div>
              <details class="warn" open v-if="failures.length">
                <summary>{{ failures.length }} 个包未能读取</summary>
                <p v-for="s in failures">{{ base(s.path) }} · {{ s.error }}</p>
              </details>
              <div class="tools">
                <label class="search"
                  ><Search /><input
                    v-model="term"
                    type="search"
                    aria-label="搜索包内文件名或路径"
                    placeholder="搜索包内文件名或路径"
                /></label>
                <select v-model="type" aria-label="文件类型">
                  <option value="">全部类型</option>
                  <option v-for="v in ['图片', '文本', '文档', '影音', '其他']">{{ v }}</option>
                </select>
              </div>
              <div class="filegrid colhead" :class="{ multi: cross }">
                <input
                  type="checkbox"
                  aria-label="选择全部匹配项"
                  :checked="!!matched.length && count(matched) === matched.length"
                  :indeterminate="count(matched) > 0 && count(matched) < matched.length"
                  @change="mark(matched, $event.target.checked)"
                />
                <span>{{ flat ? '包内路径 · ' + matched.length + ' 项' : '名称' }}</span
                ><span v-if="cross">来源</span><span class="num">大小</span>
              </div>
              <div class="scroll entries" :key="String(flat) + active">
                <div
                  v-for="f in rows.slice(0, limit)"
                  :key="f.id"
                  class="filegrid fileline"
                  :class="{ multi: cross, chosen: selected.has(f.id) }"
                >
                  <input
                    type="checkbox"
                    :aria-label="'选择 ' + f.path"
                    :checked="count(itemsFor(f)) === f.end - f.start"
                    :indeterminate="count(itemsFor(f)) > 0 && count(itemsFor(f)) < f.end - f.start"
                    @change="mark(itemsFor(f), $event.target.checked)"
                  />
                  <button
                    class="entryname"
                    :disabled="!!busy"
                    :title="f.path"
                    :style="{ paddingLeft: (flat ? 0 : Math.min(f.depth, 6) * 19) + 'px' }"
                    @click="open(f)"
                  >
                    <component
                      v-if="!flat && f.children.length"
                      :is="expanded.has(f.id) ? ChevronDown : ChevronRight"
                      class="chev"
                    /><span v-else-if="!flat" class="chev" />
                    <component
                      :is="
                        f.dir
                          ? expanded.has(f.id)
                            ? FolderOpen
                            : Folder
                          : kind(f.name) === '图片'
                            ? FileImage
                            : kind(f.name) === '文本'
                              ? FileText
                              : File
                      "
                      :class="f.dir ? 'folder' : kind(f.name) === '图片' ? 'picture' : 'doc'"
                    />
                    <span class="crop">{{ flat ? f.path : f.name }}</span>
                    <Eye class="peek" v-if="!f.dir" />
                  </button>
                  <span v-if="cross" class="crop muted" :title="f.archive">{{ base(f.archive) }}</span>
                  <span class="num">{{ bytes(f.size) }}</span>
                </div>
                <button class="more" v-if="rows.length > limit" @click="limit += 300">显示更多</button>
                <p v-if="!rows.length" class="pad muted">
                  {{ leaves.length ? '没有匹配的文件' : '没有可显示的条目' }}
                </p>
              </div>
              <footer class="actions">
                <div class="grow">
                  <template v-if="chosen.length"
                    >已选 <b>{{ chosen.length }}</b> 项 · {{ totalSize(chosen) }}
                    <button class="link" @click="selected.clear()">清空</button>
                    <small v-if="chosen.length > count(matched)"
                      >含 {{ chosen.length - count(matched) }} 个筛选外的项目</small
                    ></template
                  >
                </div>
                <button :disabled="!!busy || !chosen.length" @click="download(chosen)">
                  <Download />下载
                </button>
                <button
                  class="primary"
                  :disabled="!!busy || !(chosen.length || matched.length)"
                  @click="startExtract(sources(chosen.length ? chosen : matched))"
                >
                  <FolderInput />{{
                    chosen.length ? '提取所选' : term || type ? '提取匹配项' : '全部提取'
                  }}
                </button>
              </footer>
            </template>
          </section>
          <section v-if="tab === 'create'" :inert="!!busy && !modal">
            <div class="packgrid colhead">
              <span>来源 · {{ pack.length }} 项</span>
              <div class="row packhead">
                <span class="grow">包内路径</span>
                <button v-if="pack.length" class="link" @click="pack = []" :disabled="!!busy">
                  清空列表
                </button>
              </div>
            </div>
            <div class="scroll basket">
              <div class="empty" v-if="!pack.length">
                <FolderInput />
                <p>点 ＋ 添加文件或文件夹，可编辑包内路径。</p>
              </div>
              <div class="packgrid fileline" v-for="(f, i) in pack" :key="f.path">
                <span class="row"
                  ><Folder v-if="f.dir" class="folder" /><File v-else class="doc" /><bdi
                    dir="rtl"
                    class="crop"
                    :title="f.path"
                    ><span dir="ltr">{{ f.path }}</span></bdi
                  ></span
                >
                <input
                  v-model="f.alias"
                  :disabled="!!busy"
                  :aria-label="f.name + ' 包内路径'"
                  placeholder="目录/文件名"
                />
                <button
                  class="icon quiet"
                  :disabled="!!busy"
                  :aria-label="'移除 ' + f.name"
                  @click="pack.splice(i, 1)"
                >
                  <X />
                </button>
              </div>
            </div>
            <fieldset class="form packform" :disabled="!!busy">
              <div class="cols">
                <label class="field"
                  >压缩包名称<input v-model.trim="packName" placeholder="无需扩展名"
                /></label>
                <label class="field"
                  >格式<select v-model="format" aria-label="格式">
                    <option value="zip">ZIP</option>
                    <option value="7z">7z</option>
                    <option value="tar">TAR（仅打包）</option>
                    <option value="tar.gz">TAR.GZ</option>
                    <option value="tar.xz">TAR.XZ</option>
                    <option value="tar.zst">TAR.ZST</option>
                  </select></label
                >
              </div>
              <div class="field">
                保存位置<button class="pathbtn" @click="dirField = 'parent'">
                  <FolderOpen /><span class="crop">{{ parent || '选择目录' }}</span
                  ><ChevronRight />
                </button>
              </div>
              <details class="advanced">
                <summary>
                  高级参数 <span class="muted">{{ packSummary }}</span>
                </summary>
                <div v-if="modes.length" class="pack-options">
                  <label class="field"
                    >{{ modeLabel }}
                    <select v-model="compression" :aria-label="modeLabel">
                      <option v-if="invalidLevel" :value="compression" disabled>
                        {{ compression }} · 不适用于此密码
                      </option>
                      <option v-for="[key, label] in modes" :key="key" :value="key">{{ label }}</option>
                    </select>
                  </label>

                  <label v-if="lzma" class="field"
                    >字典大小
                    <select v-model="dictionary" aria-label="字典大小">
                      <option :value="0">自动 · {{ threads === 4 ? 4 : 8 }} MiB</option>
                      <option v-for="n in [1, 2, 4, 8, 16]" :value="n" :disabled="n > 4 && threads === 4">
                        {{ n }} MiB
                      </option>
                    </select>
                  </label>
                  <label v-if="threaded" class="field"
                    >线程上限
                    <select v-model="threads" aria-label="线程上限">
                      <option
                        v-for="n in [1, 2, 4]"
                        :value="n"
                        :disabled="n === 4 && lzma && dictionary > 4"
                      >
                        {{ n }}
                      </option>
                    </select>
                  </label>
                  <label v-if="lzma" class="field"
                    >LZMA2 模式
                    <select v-model="nonSolid" aria-label="LZMA2 模式">
                      <option :value="false">固实 · 合并压缩</option>
                      <option :value="true">非固实 · 单独压缩</option>
                    </select>
                  </label>
                </div>
                <div v-if="supportsEncryption" class="pack-options">
                  <label class="field"
                    >加密密码（可选）<input
                      type="password"
                      autocomplete="new-password"
                      v-model="password"
                      :placeholder="format === 'zip' ? '文件名仍然可见' : '同时加密文件名'"
                  /></label>
                  <label class="field"
                    >确认密码<input
                      type="password"
                      autocomplete="new-password"
                      v-model="confirmPass"
                      :placeholder="password ? '再次输入密码' : '留空不加密'"
                  /></label>
                  <label class="field"
                    >分卷大小（MiB）<input
                      type="number"
                      min="0"
                      step="1"
                      v-model.number="part"
                      title="0 不分卷"
                      placeholder="0 不分卷"
                  /></label>
                </div>

                <p v-if="lzma && (dictionary > 4 || threads === 4)" class="muted">
                  4 线程最多使用 4 MiB 字典，以限制内存占用。
                </p>
                <p v-if="unicodeZip && !invalidLevel" class="muted">
                  此密码使用兼容编码器，可选标准或仅存储，不调线程。
                </p>
                <label title="写入前解码每个文件，对比 SHA-256，耗时较长"
                  ><input type="checkbox" v-model="verifyPack" />写入前校验内容</label
                >
              </details>
              <p v-if="incompatible" class="alert">
                TAR 系列不支持加密或分卷。<button class="link" @click="clearProtectedOptions">
                  清除密码和分卷设置
                </button>
              </p>
              <p v-if="invalidLevel" class="alert">
                非 ASCII 的 ZIP 密码只能选标准或仅存储。要保留数字等级，请改用英文、数字或半角符号。
              </p>
              <p class="alert" v-if="supportsEncryption && password !== confirmPass">
                两次输入的密码不一致
              </p>
            </fieldset>
            <footer class="actions">
              <div class="grow crop muted">
                <template v-if="packName"
                  >{{ packName }} / {{ packName }}.{{ format
                  }}{{ part && supportsEncryption ? '.001' : '' }}</template
                >
              </div>
              <button
                class="primary"
                :disabled="
                  !!busy ||
                  !pack.length ||
                  !packName ||
                  !parent ||
                  incompatible ||
                  invalidLevel ||
                  password !== confirmPass ||
                  part < 0 ||
                  !Number.isInteger(Number(part))
                "
                @click="create"
              >
                <Archive />开始创建
              </button>
            </footer>
          </section>
          <Monitors
            v-if="tab === 'watch'"
            :watches="tasks.watches"
            :busy="!!busy"
            @stop="command('stop', { id: $event })"
            @open="goOutput"
            @verify="verify"
            @add="newWatch"
          />
        </div>
      </div>
      <Modal
        v-if="modal"
        :wide="['preview', 'extract', 'report'].includes(modal)"
        :locked="!!busy && modal !== 'tasks' && modal !== 'help'"
        :title="
          {
            preview: preview.f?.name,
            extract: resultPlans ? '提取结果' : plans ? '核对解压预览' : '提取到 NAS',
            help: '使用说明',
            watch: '新建监控',
            report: '快照核验',
            tasks: '最近任务',
          }[modal]
        "
        @close="close"
      >
        <Feedback
          :busy="busy"
          :error="error"
          :id="jobID"
          @cancel="command('cancel', { id: jobID })"
          @dismiss="error = ''"
        />
        <template v-if="modal === 'preview'">
          <p class="pad muted wrap">
            {{ base(preview.f.archive) }} / {{ preview.f.path }} · {{ bytes(preview.f.size) }}
          </p>
          <div class="scroll preview" :class="previewSize(preview.f)">
            <img
              v-if="preview.url"
              :src="preview.url"
              :alt="preview.f.name"
              @error="error = '图片无法解码'"
            />
            <pre v-else-if="preview.text !== undefined">{{ preview.text }}</pre>
            <p v-else-if="!busy && !error" class="muted">
              可预览 12 MiB 以内的文本和图片。此文件可下载或提取。
            </p>
          </div>
          <footer>
            <span v-if="preview.truncated" class="muted grow">仅显示前 256 KiB</span
            ><button :disabled="!!busy" @click="download([preview.f])"><Download />下载</button
            ><button class="primary" :disabled="!!busy" @click="startExtract(sources([preview.f]))">
              提取到 NAS
            </button>
          </footer>
        </template>
        <template v-if="modal === 'extract'">
          <template v-if="!plans">
            <fieldset class="form scroll" :disabled="!!busy">
              <div class="row">
                <FileArchive /><b class="grow crop">{{
                  inputs.length === 1 ? base(inputs[0].path) : inputs.length + ' 个压缩包'
                }}</b>
                <button class="link" @click="editSettings(inputs)">
                  <KeyRound />{{ inputs.some((i) => i.stamp) ? '设置密码' : '密码与编码' }}
                </button>
              </div>
              <div class="field">
                保存位置<button class="pathbtn" @click="dirField = 'parent'">
                  <FolderOpen /><span class="crop">{{ parent || '选择目录' }}</span
                  ><ChevronRight />
                </button>
              </div>
              <label class="field">新目录名称<input v-model.trim="extractName" /></label>
              <label><input type="checkbox" v-model="group" />每个包使用独立子目录</label>
              <label><input type="checkbox" v-model="strip" />移除包内唯一的外层文件夹</label>
              <label class="field"
                >包内目标重名时<select v-model="conflict">
                  <option value="rename">自动编号，保留全部</option>
                  <option value="skip">跳过后来的同名项</option>
                </select></label
              >
            </fieldset>
            <footer>
              <span class="muted grow">预览不会修改 NAS 文件</span
              ><button class="primary" :disabled="!!busy || !parent || !extractName" @click="plan">
                预览解压<ArrowRight />
              </button>
            </footer>
          </template>
          <template v-else>
            <div class="pad wrap">
              <strong><FolderInput />{{ parent }} / {{ extractName }}</strong>
              <p>
                {{ resultPlans ? '已提取' : '准备提取' }} {{ usable.length }} 项 ·
                {{ totalSize(usable) }} · {{ mapped.filter((e) => e.conflict).length }} 项重名
              </p>
            </div>
            <div class="scroll">
              <template v-for="p in resultPlans || plans">
                <p class="alert pad" v-if="p.error">{{ base(p.path) }} · {{ p.error }}</p>
                <p class="hint" v-else-if="p.wrapper">
                  {{ base(p.path) }} · {{ strip ? '移除' : '保留' }}外层目录 {{ p.wrapper }}
                </p>
              </template>
              <div class="mapgrid colhead"><span>来源 / 包内路径</span><span>最终相对路径</span></div>
              <div class="mapgrid fileline" v-for="e in mapped.slice(0, mappingLimit)">
                <div>
                  <small>{{ base(e.source) }}</small
                  >{{ e.path }}
                </div>
                <div :class="{ changed: e.conflict }">
                  {{ e.target || '跳过'
                  }}<small v-if="e.conflict">{{ e.target ? '重名 · 已编号' : '重名' }}</small>
                </div>
              </div>
              <button class="more" v-if="mapped.length > mappingLimit" @click="mappingLimit += 300">
                显示更多
              </button>
            </div>
            <footer v-if="!resultPlans">
              <span class="muted grow">有错误的压缩包将跳过</span
              ><button
                :disabled="!!busy"
                @click="
                  () => {
                    plans = null
                    resetMessages()
                  }
                "
              >
                返回调整</button
              ><button class="primary" :disabled="!!busy || !usable.length" @click="extract">
                确认提取
              </button>
            </footer>
            <footer v-else><button @click="close">完成</button></footer>
          </template>
        </template>
        <template v-if="modal === 'watch'">
          <fieldset class="form scroll" :disabled="!!busy">
            <div role="radiogroup" aria-label="监控方式" class="watch-mode">
              <label
                ><input
                  type="radio"
                  name="mode"
                  value="archive"
                  v-model="watchMode"
                /><Archive />监控归档</label
              >
              <label
                ><input
                  type="radio"
                  name="mode"
                  value="extract"
                  v-model="watchMode"
                /><FolderOutput />监控解压</label
              >
            </div>
            <div class="field">
              监控目录<button class="pathbtn" @click="dirField = 'source'">
                <Folder /><span class="crop">{{ watchSource || '选择来源目录' }}</span
                ><ChevronRight />
              </button>
            </div>
            <div class="field">
              保存位置<button class="pathbtn" @click="dirField = 'parent'">
                <FolderInput /><span class="crop">{{ parent || '选择来源目录以外的位置' }}</span
                ><ChevronRight />
              </button>
            </div>
            <div class="cols">
              <label class="field"
                >扫描间隔<select v-model.number="interval" aria-label="扫描间隔">
                  <option :value="10">10 秒（测试）</option>
                  <option :value="60">1 分钟</option>
                  <option :value="300">5 分钟</option>
                  <option :value="3600">1 小时</option>
                  <option :value="86400">1 天</option>
                </select></label
              >
              <label class="field"
                >{{ watchMode === 'extract' ? '解压数量上限' : '快照数量上限'
                }}<input type="number" v-model.number="quota" min="1" max="100"
              /></label>
            </div>
            <label v-if="watchMode === 'extract'"
              ><input v-model="includeExisting" type="checkbox" />同时处理已有压缩包</label
            >
            <p class="hint" v-if="watchMode === 'extract'">
              仅监控当前目录。新包或分卷更新后，连续两次扫描稳定才解压到独立目录。保留原包，需密码的包请手动提取。
            </p>
            <p class="hint" v-else>
              含子目录。首次和变更后，连续两次扫描稳定才保存完整 ZIP
              快照。快照未加密，请检查目标权限和空间。
            </p>
          </fieldset>
          <footer>
            <span class="grow muted">关闭窗口后继续，登录失效或服务重启后停止。</span>
            <button
              class="primary"
              :disabled="!!busy || !parent || !watchSource || quota < 1 || quota > 100"
              @click="startWatch"
            >
              开启监控
            </button>
          </footer>
        </template>
        <div v-if="modal === 'report'" class="scroll pad">
          <h2 :class="verified.match ? 'success' : 'alert'">
            {{ verified.match ? 'SHA-256 与清单一致' : 'SHA-256 不匹配，请检查文件与清单' }}
          </h2>
          <p>{{ verified.archive }}</p>
          <code>{{ verified.sha256 }}</code>
          <p class="muted">
            {{ verified.previous ? '上一版 ' + verified.previous : '初始快照' }} · 变更由清单记录
          </p>
          <details v-for="(v, k) in verified.changes" :open="v?.length > 0" class="pad">
            <summary>
              {{ { added: '新增', changed: '修改', removed: '移除' }[k] }} · {{ v?.length || 0 }}
            </summary>
            <pre>{{ v?.join('\n') }}</pre>
          </details>
        </div>
        <footer v-if="modal === 'report' && verified.recovery">
          <span class="grow muted">已修改和移除的项目将从上一版提取到新目录</span>
          <button class="primary" @click="recover"><History />从上版找回</button>
        </footer>
        <div class="scroll" v-if="modal === 'tasks'">
          <p class="pad muted">{{ tasks.jobs.length ? '当前会话 · 最近 30 分钟' : '暂无任务' }}</p>
          <div class="task" v-for="j in tasks.jobs">
            <div class="row">
              <b>{{ actionNames[j.action] }}</b
              ><span class="grow crop">{{ j.title }}</span
              ><small>{{ clock(j.started) }}</small
              ><button v-if="!j.done" @click="command('cancel', { id: j.id })">取消</button>
            </div>
            <p :class="j.error ? 'alert' : 'muted'">{{ j.error || j.message }}</p>
          </div>
        </div>
        <div class="help scroll" v-if="modal === 'help'">
          <h2>
            归档工坊 <small>v{{ version }}</small>
          </h2>
          <h3>打开与搜索</h3>
          <p>
            支持 ZIP、7z、RAR、TAR，以及 GZ、BZ2、XZ、ZST 压缩的 TAR 或单个文件。分卷放在同一目录，从 .001
            或第一个 RAR
            打开。跨包搜索默认读取当前列表中的包，也可先勾选范围。切换编码会重新载入目录并清空选择。
          </p>
          <h3>提取与创建</h3>
          <p>
            输出到新目录，预览通过后仍需检查实际提取结果。单批最多 128 个包、5 万项，输入及展开各限 16
            GiB，浏览器下载限 512 MiB。多项下载为未加密 ZIP。创建 ZIP 和 7z 时可选加密和分卷，0
            表示不分卷。
          </p>
          <p>
            展开高级参数可设密码、分卷和压缩等级。ZIP、7z 使用内置 7-Zip。ZIP 密码含非 ASCII
            字符时使用兼容编码器，只能选标准或仅存储。7z 固实适合大量相似文件，非固实方便逐个提取。TAR
            系列不加密、不分卷。TAR.XZ 字典越大，所需内存越多。勾选内容校验会在写入前解码，逐文件核对
            SHA-256，耗时较长。
          </p>
          <h3>权限与快照</h3>
          <p>
            通过当前 TOS
            会话读写。需要目标目录的创建、上传、读取和重命名权限。上传中断时请在文件管理器核对临时目录。打开
            snapshot- 快照可核验并查看变更，有修改或移除的条目时，可从上一版找回。清单仅供完整性比对。
          </p>
          <h3>目录监控</h3>
          <p>
            按名称、大小和修改时间检测变化。监控解压默认只处理新到或有变化的包。当前目录的分卷需放在一起，缺卷补齐后会重新检测。单包失败会记录原因，同一版本不重复尝试。达到设定数量上限后停止。
          </p>
          <p>
            密码保留在本页内存。刷新页面可清除密码。
            <a :href="`./privacy.txt?v=${version}`" target="_blank" rel="noopener">隐私政策</a>
          </p>
        </div>
      </Modal>
      <Modal v-if="dirField" title="选择目录" @close="dirField = ''">
        <Picker
          mode="dir"
          :initial="(dirField === 'parent' ? parent : watchSource) || dir"
          @select="setDir"
        />
      </Modal>
      <Modal v-if="editing.length" title="压缩包设置" @close="editing = []">
        <div class="scroll form">
          <div v-for="f in editing" class="field">
            <b class="wrap">{{ base(f.path) }}</b>
            <div class="cols">
              <input
                aria-label="密码"
                v-model="f.password"
                placeholder="密码（可留空）"
                type="password"
                autocomplete="off"
              />
              <select
                aria-label="文件名编码"
                v-if="isZip(f.path) && !(modal === 'extract' && inputs.some((i) => i.stamp))"
                v-model="f.encoding"
              >
                <option v-for="[k, v] in encodings" :value="k">{{ v }}</option>
              </select>
            </div>
          </div>
        </div>
        <footer>
          <span v-if="!modal" class="grow muted">应用后会清空包内选择</span
          ><button class="primary" @click="applySettings">应用</button>
        </footer>
      </Modal>
    </div>
  </TosAppShell>
</template>
