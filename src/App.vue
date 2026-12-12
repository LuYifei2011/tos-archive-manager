<script setup>
import { TosAppShell } from 'tos-app-ui-kit'
import { version } from '../package.json'
import Feedback from './Feedback.vue'
import { ref, shallowRef, computed, watch, onMounted, onUnmounted } from 'vue'
import {
  Archive,
  FolderOpen,
  Folder,
  FolderSearch,
  FolderOutput,
  File,
  FileArchive,
  FolderInput,
  Download,
  X,
  Clock,
  HelpCircle,
  CheckCircle,
  ChevronLeft,
  ChevronRight,
  KeyRound,
  ArrowRight,
  Activity,
  ShieldCheck,
  PanelLeft,
  History,
} from '@lucide/vue'
import ArchiveEntries from './ArchiveEntries.vue'
import ExtractionPlan from './ExtractionPlan.vue'
import Monitors from './Monitors.vue'
import Picker from './Picker.vue'
import Modal from './Modal.vue'
import { api, actionNames, base, bytes, kind, stem, downloadLimit, clock } from './data'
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
const listing = ref(0),
  selected = shallowRef(new Set())
const preview = ref({}),
  previewFiles = shallowRef([]),
  previewIndex = ref(0),
  verified = ref(null)
let lastExtractParent = '',
  rememberExtractParent = false
const createParent = ref(''),
  extractParent = ref(''),
  watchParent = ref(''),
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
  resultPlans = shallowRef(null)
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
function mark(items, yes) {
  const next = new Set(selected.value)
  for (const f of items) next[yes ? 'add' : 'delete'](f.id)
  selected.value = next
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
const invalidPart = computed(
  () => !Number.isInteger(Number(part.value)) || part.value < 0 || part.value > 16384,
)
const invalidQuota = computed(
  () => !Number.isInteger(quota.value) || quota.value < 1 || quota.value > 100,
)
const directories = {
  create: createParent,
  extract: extractParent,
  watch: watchParent,
  source: watchSource,
}
const monitored = computed(() => tasks.value.watches.filter((w) => !w.stopped).length)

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
  previewFiles.value = []
  editing.value = []
}
function switchTab(to) {
  resetMessages()
  tab.value = to
  drawer.value = ''
  if (to === 'watch') refresh()
}
function setDir(p) {
  directories[dirField.value].value = p
  dirField.value = ''
}
function selectFile(f) {
  if (tab.value === 'browse') inspect([f])
  else addFiles([f])
}
function addFiles(files) {
  const pending = files.filter((f) => !added.value.has(f.path))
  if (!pending.length) return
  pack.value.push(...pending.map((f) => ({ ...f, alias: f.name })))
  resetMessages()
}
function goOutput(p) {
  close()
  switchTab('browse')
  catalogs.value = []
  selected.value = new Set()
  drawer.value = 'show'
  picker.value.go(p)
}
function denyAccess() {
  denied.value = true
  close()
  password.value = ''
  confirmPass.value = ''
  settings.value.clear()
  catalogs.value = []
  tasks.value = { watches: [], jobs: [] }
}
async function refresh() {
  if (denied.value) return
  try {
    tasks.value = await api('tasks')
  } catch (e) {
    error.value = e.message
  }
}
let refreshTimer
onMounted(() => {
  window.addEventListener('denied', denyAccess)
  window.addEventListener('keydown', navigatePreview)
  refresh()
  refreshTimer = setInterval(() => {
    if (!document.hidden && (tab.value === 'watch' || modal.value === 'tasks')) refresh()
  }, 3500)
})
onUnmounted(() => {
  window.removeEventListener('denied', denyAccess)
  window.removeEventListener('keydown', navigatePreview)
  clearInterval(refreshTimer)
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
    else listing.value++
    selected.value = new Set()
    cross.value = multi
    catalogs.value = res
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
function navigatePreview(event) {
  if (modal.value !== 'preview' || event.altKey || event.metaKey || event.ctrlKey || event.shiftKey)
    return
  if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
  event.preventDefault()
  showPreview(previewIndex.value + (event.key === 'ArrowLeft' ? -1 : 1))
}
function previewSize(f) {
  if (f.size > 12 * 1024 ** 2) return ''
  if (kind(f.name) === '图片') return 'full'
  if (kind(f.name) === '文本') return f.size <= 512 ? 'short' : 'full'
  return ''
}
function openPreview(file, files) {
  previewFiles.value = files
  showPreview(files.indexOf(file))
}
function showPreview(index) {
  if (busy.value || !previewFiles.value[index]) return
  const f = previewFiles.value[index]
  if (preview.value.url) URL.revokeObjectURL(preview.value.url)
  resetMessages()
  previewIndex.value = index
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
function startExtract(arr, destination = '') {
  resetMessages()
  close()
  inputs.value = arr
  plans.value = null
  resultPlans.value = null
  group.value = arr.length > 1
  extractName.value = (arr.length === 1 ? stem(arr[0].path) : '批量') + '-提取'
  // Recovery and manual monitor actions supply their own destination.
  rememberExtractParent = !destination
  extractParent.value = destination || lastExtractParent || arr[0].path.split('/').slice(0, -1).join('/')
  modal.value = 'extract'
}
const extractInput = () => ({
  parent: extractParent.value,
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
  startExtract([previous], folder)
  extractName.value = verified.value.root + '-找回'
  strip.value = true
}
function adjustPlan() {
  plans.value = null
  resetMessages()
}
function plan() {
  run('plan', extractInput(), (res) => {
    plans.value = res
  })
}
function extract() {
  const arg = extractInput()
  const allowed = new Map(plans.value.filter((s) => !s.error).map((s) => [s.path, s]))
  arg.sources = arg.sources
    .filter((s) => allowed.has(s.path))
    .map((s) => ({ ...s, stamp: allowed.get(s.path).stamp, token: allowed.get(s.path).token }))
  run('extract', arg, (res) => {
    if (rememberExtractParent && res.some((s) => s.entries?.some((e) => e.target))) {
      lastExtractParent = arg.parent
    }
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
    parent: createParent.value,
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
        parent: watchParent.value,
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
            @add-many="addFiles"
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
          <section v-show="tab === 'browse'" :inert="!!busy && !modal">
            <div v-if="!catalogs.length" v-show="!busy || !!modal" class="empty">
              <FolderSearch />
              <h2>选择压缩包</h2>
              <p>点文件名浏览，勾选多个包可批量解压。</p>
            </div>
            <ArchiveEntries
              v-else
              :key="listing"
              :catalogs="catalogs"
              :cross="cross"
              :locked="!!busy"
              :selected="selected"
              @mark="mark"
              @preview="openPreview"
              @download="download"
              @extract="startExtract(sources($event))"
            >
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
            </ArchiveEntries>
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
                <p>从文件列表逐项或批量添加，再编辑包内路径。</p>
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
                保存位置<button class="pathbtn" @click="dirField = 'create'">
                  <FolderOpen /><span class="crop">{{ createParent || '选择目录' }}</span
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
                      <option
                        v-for="n in [1, 2, 4, 8, 16]"
                        :value="n"
                        :disabled="n > 4 && threads === 4"
                      >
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
                      max="16384"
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
              <p v-if="invalidPart" class="alert">分卷大小请输入 0 至 16384 的整数，0 表示不分卷。</p>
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
                  !createParent ||
                  incompatible ||
                  invalidLevel ||
                  password !== confirmPass ||
                  invalidPart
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
            @manual="(path, destination) => startExtract([{ path }], destination)"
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
          <div class="row pad preview-meta">
            <span class="grow wrap muted" :title="preview.f.archive + ' / ' + preview.f.path"
              >{{ base(preview.f.archive) }} / {{ preview.f.path }}</span
            >
            <span class="muted">{{ bytes(preview.f.size) }}</span>
          </div>
          <div
            class="scroll preview"
            :class="previewFiles.length > 1 ? 'full' : previewSize(preview.f)"
            :key="previewIndex"
          >
            <img
              v-if="preview.url"
              :src="preview.url"
              :alt="preview.f.name"
              @error="error = '图片无法解码'"
            />
            <pre v-else-if="preview.text !== undefined">{{ preview.text }}</pre>
            <p v-else-if="!busy && !error" class="muted">仅支持预览 12 MiB 以内的文本和图片。</p>
          </div>
          <p v-if="preview.truncated" class="hint">仅显示前 256 KiB</p>
          <p v-if="preview.f.size > downloadLimit" class="hint">超过 512 MiB，请提取到 NAS 后查看。</p>
          <footer class="preview-actions">
            <div class="row grow">
              <template v-if="previewFiles.length > 1">
                <button
                  class="icon"
                  aria-label="上一个文件"
                  title="上一个文件（←）"
                  :disabled="!!busy || previewIndex === 0"
                  @click="showPreview(previewIndex - 1)"
                >
                  <ChevronLeft />
                </button>
                <span class="num">{{ previewIndex + 1 }} / {{ previewFiles.length }}</span>
                <button
                  class="icon"
                  aria-label="下一个文件"
                  title="下一个文件（→）"
                  :disabled="!!busy || previewIndex === previewFiles.length - 1"
                  @click="showPreview(previewIndex + 1)"
                >
                  <ChevronRight />
                </button>
              </template>
              <label
                ><input
                  type="checkbox"
                  :checked="selected.has(preview.f.id)"
                  @change="mark([preview.f], $event.target.checked)"
                />加入已选</label
              >
            </div>
            <button :disabled="!!busy || preview.f.size > downloadLimit" @click="download([preview.f])">
              <Download />下载当前文件
            </button>
            <button class="primary" :disabled="!!busy" @click="startExtract(sources([preview.f]))">
              提取当前文件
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
                保存位置<button class="pathbtn" @click="dirField = 'extract'">
                  <FolderOpen /><span class="crop">{{ extractParent || '选择目录' }}</span
                  ><ChevronRight />
                </button>
              </div>
              <label class="field">新目录名称<input v-model.trim="extractName" /></label>
              <label><input type="checkbox" v-model="group" />每个包使用独立子目录</label>
              <label><input type="checkbox" v-model="strip" />移除包内唯一的外层文件夹</label>
              <label class="field"
                >包内目标重名时<select v-model="conflict" aria-label="包内目标重名时">
                  <option value="rename">自动编号，保留全部</option>
                  <option value="skip">跳过后来的同名项</option>
                </select></label
              >
            </fieldset>
            <footer>
              <span class="muted grow">预览不会修改 NAS 文件</span
              ><button
                class="primary"
                :disabled="!!busy || !extractParent || !extractName"
                @click="plan"
              >
                预览解压<ArrowRight />
              </button>
            </footer>
          </template>
          <ExtractionPlan
            v-else
            :plans="resultPlans || plans"
            :finished="!!resultPlans"
            :strip="strip"
            :destination="extractParent + '/' + extractName"
            :locked="!!busy"
            @back="adjustPlan"
            @confirm="extract"
            @close="close"
          />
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
              保存位置<button class="pathbtn" @click="dirField = 'watch'">
                <FolderInput /><span class="crop">{{ watchParent || '选择来源目录以外的位置' }}</span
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
            <p v-if="invalidQuota" class="alert">数量上限请输入 1 至 100 的整数。</p>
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
              :disabled="!!busy || !watchParent || !watchSource || invalidQuota"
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
            支持 ZIP、7z、RAR、TAR，以及 GZ、BZ2、XZ、ZST 压缩的 TAR 或单个文件。分卷放在同一目录，从
            .001 或第一个 RAR
            打开。跨包搜索默认读取当前列表中的包，也可先勾选范围。切换编码会重新载入目录并清空选择。
          </p>
          <p>
            选择「平铺」可列出所有层级的文件。点列名切换排序，排序不改变重名处理顺序。在预览里可用左右方向键逐个查看，勾选「加入已选」后，关闭预览并点「查看已选」核对全部项目。
          </p>
          <p>
            筛选会保留已选项。提取时优先处理全部已选项，未勾选时处理全部匹配项。解压预览中的搜索和「仅看重名」只影响显示范围。
          </p>
          <h3>提取与创建</h3>
          <p>
            输出到新目录，预览通过后仍需检查实际提取结果。单批最多 128 个包、5 万项，输入及展开各限 16
            GiB，浏览器下载限 512 MiB。多项下载为未加密 ZIP。创建 ZIP 和 7z 时可选加密和分卷，0
            表示不分卷。
          </p>
          <p>
            创建压缩包时，可先按名称筛选，再点「批量添加」，每次最多添加 100
            项。展开高级参数可设密码、分卷和压缩等级。ZIP、7z 使用内置 7-Zip。ZIP 密码含非 ASCII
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
            失败记录可点「手动提取」，补充密码或调整编码，预览后再确认。按名称、大小和修改时间检测变化。监控解压默认只处理新到或有变化的包。当前目录的分卷需放在一起，缺卷补齐后会重新检测。单包失败会记录原因，同一版本不重复尝试。达到设定数量上限后停止。
          </p>
          <p>
            密码保留在本页内存。刷新页面可清除密码。
            <a :href="`./privacy.txt?v=${version}`" target="_blank" rel="noopener">隐私政策</a>
          </p>
        </div>
      </Modal>
      <Modal v-if="dirField" title="选择目录" @close="dirField = ''">
        <Picker mode="dir" :initial="directories[dirField].value || dir" @select="setDir" />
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
