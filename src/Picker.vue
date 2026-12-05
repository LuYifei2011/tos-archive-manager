<script setup>
import { ref, computed, watch } from 'vue'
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
const props = defineProps({ mode: String, initial: String, current: String, added: Set, locked: Boolean })
const emit = defineEmits(['select', 'dir', 'batch', 'search', 'dev'])
const entries = ref([]),
  cwd = ref(''),
  loading = ref(false),
  error = ref(''),
  term = ref(''),
  checked = ref(new Set()),
  limit = ref(250),
  filter = ref(false)
const files = computed(() =>
  entries.value.filter(
    (f) =>
      (f.dir || props.mode === 'create' || (props.mode === 'browse' && f.archive)) &&
      f.name.toLowerCase().includes(term.value.trim().toLowerCase()),
  ),
)
const archives = computed(() => files.value.filter((f) => f.archive))
const batch = computed(() => entries.value.filter((f) => checked.value.has(f.path)))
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
    limit.value = 250
    emit('dir', path, res.entries)
    if (auto && res.entries.length === 1 && !path) return go(res.entries[0].path)
  } catch (e) {
    error.value = e.message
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
  const remove = archives.value.every((f) => checked.value.has(f.path))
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
    limit.value = 250
  },
)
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
    <input v-if="filter" v-model="term" placeholder="按名称筛选当前目录" type="search" class="inset" />
    <div class="listlabel" v-if="mode === 'browse' && (archives.length || batch.length)">
      <label
        ><input
          type="checkbox"
          :disabled="!archives.length"
          :checked="!!archives.length && archives.every((f) => checked.has(f.path))"
          :indeterminate="
            archives.some((f) => checked.has(f.path)) && !archives.every((f) => checked.has(f.path))
          "
          @change="toggleAll"
        />
        压缩包 · {{ archives.length }}</label
      >
      <button
        class="link"
        :disabled="locked || (!archives.length && !batch.length)"
        @click="$emit('search', batch.length ? batch : archives)"
      >
        <Search />跨包搜索
      </button>
    </div>
    <p v-if="error" class="alert">{{ error }}</p>
    <div class="scroll" :key="cwd">
      <div
        v-for="f in files.slice(0, limit)"
        :key="f.path"
        class="pickrow"
        :class="{ active: f.path === current && mode === 'browse' }"
      >
        <input
          v-if="mode === 'browse' && f.archive"
          type="checkbox"
          :value="f.path"
          v-model="checked"
          :aria-label="'批量选择 ' + f.name"
        />
        <button
          class="pickname"
          :disabled="locked && !f.dir"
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
          :disabled="added.has(f.path) || locked"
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
    <footer v-else-if="mode === 'browse' && batch.length">
      <button class="primary wide" :disabled="locked" @click="$emit('batch', batch)">
        批量解压 {{ batch.length }} 个包
      </button>
    </footer>
  </div>
</template>
