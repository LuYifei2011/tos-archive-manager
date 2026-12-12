<script setup>
import { ref, shallowRef, computed, watch } from 'vue'
import {
  Folder,
  File,
  ArrowUp,
  RefreshCw,
  Plus,
  Check,
  Search,
  ChevronRight,
  ChevronDown,
  ListFilter,
} from '@lucide/vue'
import { api, bytes, base } from './data'
const props = defineProps({
  mode: String,
  initial: String,
  current: String,
  added: Set,
  locked: Boolean,
})
const emit = defineEmits(['select', 'dir', 'batch', 'search', 'dev', 'add-many'])
const maxArchives = 128
const addLimit = 100
const entries = shallowRef([]),
  cwd = ref(''),
  loading = ref(false),
  error = ref(''),
  term = ref(''),
  checked = ref(new Set()),
  list = ref(),
  limit = ref(250),
  filter = ref(false)
const files = computed(() => {
  const query = term.value.trim().toLowerCase()
  return entries.value.filter(
    (f) =>
      (f.dir || props.mode === 'create' || (props.mode === 'browse' && f.archive)) &&
      (!query || f.name.toLowerCase().includes(query)),
  )
})
const archives = computed(() => files.value.filter((f) => f.archive))
const batch = computed(() =>
  checked.value.size ? entries.value.filter((f) => checked.value.has(f.path)) : [],
)
const visibleChecked = computed(() =>
  archives.value.reduce((n, f) => n + Number(checked.value.has(f.path)), 0),
)
const hiddenChecked = computed(() => batch.value.length - visibleChecked.value)
const scope = computed(() => (batch.value.length ? batch.value : archives.value))
const overLimit = computed(() => scope.value.length > maxArchives)
const available = computed(() => files.value.filter((f) => !props.added.has(f.path)))
let seq = 0
async function go(path = '', auto = false) {
  const n = ++seq
  loading.value = true
  error.value = ''
  try {
    const res = await api('list', { path })
    if (n !== seq) return
    emit('dev', res.dev)

    cwd.value = path
    entries.value = res.entries
    checked.value.clear()
    term.value = ''
    emit('dir', path, res.entries)
    if (auto && res.entries.length === 1 && !path) return go(res.entries[0].path)
  } catch (e) {
    if (n === seq) error.value = e.message
  } finally {
    if (n === seq) loading.value = false
  }
}
const ancestors = computed(() => {
  const parts = cwd.value.split('/')
  const paths = ['']
  for (let i = parts[2] === 'homes' ? 4 : 3; i <= parts.length; i++) {
    paths.push(parts.slice(0, i).join('/'))
  }
  return paths
})
function jump(event) {
  const next = event.target.value
  event.target.value = cwd.value
  go(next)
}
function toggleAll() {
  const remove = visibleChecked.value === archives.value.length
  for (const f of archives.value) checked.value[remove ? 'delete' : 'add'](f.path)
}
function format(name) {
  if (/\.rar$/i.test(name)) return 'RAR'
  if (/\.zip(\.001)?$/i.test(name)) return 'ZIP'
  if (/\.7z(\.001)?$/i.test(name)) return '7Z'
  const stream = name.match(/(?<!\.tar)\.(gz|xz|bz2|zst)$/i)
  return stream ? stream[1].toUpperCase() : 'TAR'
}
go(props.initial || '', true)
watch(
  () => props.mode,
  () => {
    term.value = ''
    checked.value.clear()
  },
)
watch([entries, term, () => props.mode], () => {
  limit.value = 250
  if (list.value) list.value.scrollTop = 0
})
defineExpose({ go })
</script>
<template>
  <div class="picker">
    <div class="location">
      <button
        v-if="cwd"
        class="icon quiet"
        title="上一级"
        :disabled="loading"
        @click="go(ancestors.at(-2))"
      >
        <ArrowUp />
      </button>
      <label v-if="cwd" class="path grow" :title="cwd">
        <bdi dir="rtl"
          ><span dir="ltr">{{ mode === 'dir' ? cwd : base(cwd) }}</span></bdi
        >
        <ChevronDown />
        <select aria-label="当前目录" :value="cwd" :disabled="loading" @change="jump">
          <option v-for="p in ancestors" :value="p" :key="p">{{ p || '共享目录' }}</option>
        </select>
      </label>
      <span v-else class="grow root-name">共享目录</span>
      <button
        class="icon quiet"
        title="筛选文件"
        :aria-pressed="filter"
        @click="
          () => {
            filter = !filter
            term = ''
          }
        "
      >
        <ListFilter />
      </button>
      <button class="icon quiet" title="刷新目录" :disabled="loading" @click="go(cwd)">
        <RefreshCw :class="{ spin: loading }" />
      </button>
    </div>
    <input
      v-if="filter"
      v-model="term"
      aria-label="按名称筛选当前目录"
      placeholder="按名称筛选当前目录"
      type="search"
      class="inset"
    />
    <div class="listlabel" v-if="mode === 'browse' && (archives.length || batch.length)">
      <label
        ><input
          type="checkbox"
          :disabled="loading || !archives.length"
          :checked="!!archives.length && visibleChecked === archives.length"
          :indeterminate="visibleChecked > 0 && visibleChecked < archives.length"
          @change="toggleAll"
        />
        压缩包 · {{ archives.length }}</label
      >
      <button
        class="link"
        :disabled="locked || loading || overLimit"
        :title="'搜索' + (batch.length ? '已选的 ' : '当前列表的 ') + scope.length + ' 个包'"
        @click="$emit('search', scope)"
      >
        <Search />跨包搜索
      </button>
    </div>
    <div v-if="mode === 'create' && cwd && entries.length >= 2 && files.length" class="listlabel">
      <span aria-live="polite">
        {{ available.length ? '待添加 ' + available.length + ' 项' : '已全部添加' }}
      </span>
      <button
        class="link"
        :disabled="locked || loading || !available.length"
        @click="$emit('add-many', available.slice(0, addLimit))"
      >
        <Plus />{{ available.length > addLimit ? '添加前 ' + addLimit + ' 项' : '批量添加' }}
      </button>
    </div>
    <p v-if="mode === 'browse' && overLimit" class="hint" role="status">
      每批最多 {{ maxArchives }} 个包，请分批勾选。
    </p>
    <p v-if="error" class="alert">{{ error }}</p>
    <div ref="list" class="scroll" :key="cwd">
      <div
        v-for="f in files.slice(0, limit)"
        :key="f.path"
        class="pickrow"
        :class="{ active: f.path === current && mode === 'browse' }"
      >
        <input
          v-if="mode === 'browse' && f.archive"
          type="checkbox"
          :disabled="loading"
          :value="f.path"
          v-model="checked"
          :aria-label="'批量选择 ' + f.name"
        />
        <button
          class="pickname"
          :disabled="(locked || loading) && !f.dir"
          @click="f.dir ? go(f.path) : $emit('select', f)"
          :title="f.path"
        >
          <Folder v-if="f.dir" class="folder" /><span
            v-else-if="f.archive"
            class="format"
            :data-format="format(f.name)"
            >{{ format(f.name) }}</span
          ><File v-else />
          <span class="crop">{{ f.name }}</span>
          <small v-if="!f.dir">{{ bytes(f.size) }}</small
          ><ChevronRight v-else class="muted" />
        </button>
        <button
          v-if="mode === 'create' && cwd"
          class="icon quiet"
          :title="'添加 ' + f.name"
          :disabled="added.has(f.path) || locked || loading"
          @click="$emit('select', f)"
        >
          <Check v-if="added.has(f.path)" /><Plus v-else />
        </button>
      </div>
      <button class="more" v-if="files.length > limit" @click="limit += 250">显示更多</button>
      <p class="muted pad" v-if="!files.length">
        {{
          loading
            ? '读取目录中…'
            : term
              ? '没有匹配项'
              : mode === 'dir'
                ? '没有子目录'
                : mode === 'browse'
                  ? '没有可打开的压缩包或目录'
                  : '没有文件'
        }}
      </p>
    </div>
    <footer v-if="mode === 'dir'">
      <button class="primary wide" :disabled="loading || !cwd || !!error" @click="$emit('select', cwd)">
        选择当前目录
      </button>
    </footer>
    <footer v-else-if="mode === 'browse' && batch.length" class="batch">
      <div class="row wide">
        <span class="grow" aria-live="polite">
          已选 {{ batch.length }} 个<template v-if="hiddenChecked">
            · 筛选外 {{ hiddenChecked }} 个</template
          >
        </span>
        <button class="link" @click="checked.clear()">清空选择</button>
      </div>
      <button
        class="primary wide"
        :disabled="locked || loading || overLimit"
        @click="$emit('batch', batch)"
      >
        批量解压 {{ batch.length }} 个包
      </button>
    </footer>
  </div>
</template>
<style scoped>
.batch {
  flex-direction: column;
  gap: 4px;
}
@media (max-width: 680px) {
  .picker {
    overflow: auto;
  }
  .picker .scroll {
    min-height: 52px;
  }
}
</style>
