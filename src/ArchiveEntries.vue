<script setup>
import { computed, ref, watch } from 'vue'
import {
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  ArrowUpDown,
  Boxes,
  ChevronDown,
  ChevronRight,
  Download,
  Eye,
  File,
  FileArchive,
  FileImage,
  FileText,
  Folder,
  FolderInput,
  FolderOpen,
  List,
  ListChecks,
  ListTree,
  Search,
} from '@lucide/vue'
import { base, bytes, kind, tree, nameOrder, downloadLimit } from './data'

const props = defineProps({ catalogs: Array, cross: Boolean, locked: Boolean, selected: Set })
const emit = defineEmits(['mark', 'preview', 'download', 'extract'])
const term = ref(''),
  type = ref(''),
  source = ref('')
const review = ref(false),
  list = ref(false),
  expanded = ref(new Set())
const sortBy = ref(''),
  direction = ref(1)
const entries = ref(),
  limit = ref(300)
const active = computed(() => (props.cross ? '' : props.catalogs[0].path))
const failures = computed(() => props.catalogs.filter((c) => c.error))
const trees = computed(() => new Map(props.catalogs.map((c) => [c.path, tree(c)])))
const leaves = computed(() => [...trees.value.values()].flatMap((t) => t.leaves))
const sizeOf = (items) => items.reduce((n, f) => n + f.size, 0)
const total = computed(() => sizeOf(leaves.value))
const chosen = computed(() => {
  const { selected } = props
  return selected.size ? leaves.value.filter((f) => selected.has(f.id)) : []
})
const chosenSize = computed(() => sizeOf(chosen.value))
const filtering = computed(() => !!(term.value.trim() || type.value || source.value))
const flat = computed(() => props.cross || filtering.value || list.value || review.value)
const matched = computed(() => {
  if (review.value) return chosen.value
  if (!filtering.value) return leaves.value
  const query = term.value.trim().toLowerCase()
  const items = source.value ? trees.value.get(source.value).leaves : leaves.value
  const category = type.value
  return items.filter(
    (f) =>
      (!category || (!f.dir && category === kind(f.name))) &&
      (!query || f.path.toLowerCase().includes(query)),
  )
})
const matchedCount = computed(() => {
  if (review.value || !filtering.value) return chosen.value.length
  const { selected } = props
  return matched.value.reduce((n, f) => n + Number(selected.has(f.id)), 0)
})
const hiddenCount = computed(() => chosen.value.length - matchedCount.value)

// Sorting changes the view only. The original leaf order determines source priority on conflicts.
function sort(key) {
  const first = key === 'size' ? -1 : 1
  if (sortBy.value !== key) {
    sortBy.value = key
    direction.value = first
  } else if (direction.value === first) direction.value = -first
  else sortBy.value = ''
}
const columns = computed(() => [
  ['path', flat.value ? '包内路径' : '名称'],
  ...(props.cross ? [['archive', '来源']] : []),
  ['size', '大小'],
])
function ordered(group) {
  const key = sortBy.value
  if (!key) return group
  const sign = direction.value,
    foldersFirst = !flat.value
  return [...group].sort((a, b) => {
    if (foldersFirst && a.dir !== b.dir) return Number(b.dir) - Number(a.dir)
    return sign * (key === 'size' ? a.size - b.size : nameOrder.compare(a[key], b[key]))
  })
}
const rows = computed(() => {
  if (flat.value) return ordered(matched.value)
  const items = []
  function add(nodes) {
    for (const n of ordered(nodes)) {
      items.push(n)
      if (expanded.value.has(n.id)) add(n.children)
    }
  }
  add(trees.value.get(active.value).roots)
  return items
})
// Each directory occupies a contiguous range in its archive's original leaf list.
const prefix = computed(() => {
  const { selected } = props
  const files = leaves.value
  const arr = new Uint32Array(files.length + 1)
  for (let i = 0; i < files.length; i++) arr[i + 1] = arr[i] + Number(selected.has(files[i].id))
  return arr
})
const visible = computed(() =>
  rows.value.slice(0, limit.value).map((f) => {
    const count = !f.children.length
      ? Number(props.selected.has(f.id))
      : prefix.value[f.end] - prefix.value[f.start]
    return { f, checked: count === f.end - f.start, partial: count > 0 && count < f.end - f.start }
  }),
)
function markRow(f, yes) {
  emit('mark', trees.value.get(f.archive).leaves.slice(f.start, f.end), yes)
}
function open(f) {
  if (!f.dir)
    emit(
      'preview',
      f,
      rows.value.filter((item) => !item.dir),
    )
  else if (f.children.length) expanded.value[expanded.value.has(f.id) ? 'delete' : 'add'](f.id)
  else markRow(f, !props.selected.has(f.id))
}
function resetFilters() {
  term.value = type.value = source.value = ''
}
watch(
  () => props.catalogs,
  () => {
    review.value = false
    expanded.value.clear()
    if (!props.cross) {
      for (const f of trees.value.get(active.value).roots) {
        if (f.children.length) expanded.value.add(f.id)
      }
    }
  },
  { immediate: true },
)
watch([term, type, source, list, review, sortBy, direction, () => props.catalogs], () => {
  limit.value = 300
  if (entries.value) entries.value.scrollTop = 0
})
</script>

<template>
  <div class="titlebar">
    <div class="heading grow">
      <h1 :title="active">
        <Boxes v-if="cross" /><FileArchive v-else />
        <span class="crop">{{ cross ? '跨包搜索' : base(active) }}</span>
      </h1>
      <p class="crop">
        {{ cross ? catalogs.length + ' 个包 · ' : '' }}{{ leaves.length }} 项 · {{ bytes(total) }}
      </p>
    </div>
    <slot />
  </div>
  <details class="warn" open v-if="failures.length">
    <summary>{{ failures.length }} 个包未能读取</summary>
    <p v-for="s in failures" :key="s.path">{{ base(s.path) }} · {{ s.error }}</p>
  </details>
  <div class="tools review" v-if="review">
    <button @click="review = false"><ArrowLeft />返回列表</button>
    <b>全部已选 · {{ chosen.length }} 项</b>
    <span class="muted" v-if="chosen.length">取消勾选即可移除</span>
  </div>
  <div class="tools filters" v-else>
    <label class="search">
      <Search /><input
        v-model="term"
        type="search"
        aria-label="搜索包内文件名或路径"
        placeholder="搜索包内文件名或路径"
      />
    </label>
    <select v-if="cross" aria-label="来源压缩包" v-model="source" :title="source">
      <option value="">全部来源</option>
      <option v-for="c in catalogs" :key="c.path" :value="c.path" :disabled="!!c.error">
        {{ base(c.path) }} · {{ trees.get(c.path).leaves.length }} 项
      </option>
    </select>
    <select v-model="type" aria-label="文件类型">
      <option value="">全部类型</option>
      <option v-for="v in ['图片', '文本', '文档', '影音', '其他']">{{ v }}</option>
    </select>
    <button v-if="!cross && !filtering" @click="list = !list">
      <ListTree v-if="list" /><List v-else />{{ list ? '目录树' : '平铺' }}
    </button>
    <button v-if="filtering" class="link" @click="resetFilters">重置筛选</button>
  </div>
  <div class="filegrid colhead" :class="{ multi: cross }">
    <input
      type="checkbox"
      aria-label="选择全部匹配项"
      :disabled="!matched.length"
      :checked="!!matched.length && matchedCount === matched.length"
      :indeterminate="matchedCount > 0 && matchedCount < matched.length"
      @change="emit('mark', matched, $event.target.checked)"
    />
    <button
      v-for="[key, label] in columns"
      :key="key"
      class="sort"
      :class="{ sorted: sortBy === key, num: key === 'size' }"
      :aria-label="
        '按' + label + '排序' + (sortBy === key ? (direction === 1 ? '，当前升序' : '，当前降序') : '')
      "
      @click="sort(key)"
    >
      <span class="crop"
        >{{ label }}{{ key === 'path' && flat ? ' · ' + matched.length + ' 项' : '' }}</span
      >
      <component :is="sortBy !== key ? ArrowUpDown : direction === 1 ? ArrowUp : ArrowDown" />
    </button>
  </div>
  <div class="scroll entries" ref="entries">
    <div
      v-for="{ f, checked, partial } in visible"
      :key="f.id"
      class="filegrid fileline"
      :class="{ multi: cross, chosen: checked }"
    >
      <input
        type="checkbox"
        :aria-label="'选择 ' + f.path"
        :aria-description="cross ? base(f.archive) : undefined"
        :checked="checked"
        :indeterminate="partial"
        @change="markRow(f, $event.target.checked)"
      />
      <button
        class="entryname"
        :disabled="locked"
        :title="f.path"
        :aria-description="cross ? base(f.archive) : undefined"
        :aria-expanded="f.children.length ? expanded.has(f.id) : undefined"
        :aria-pressed="f.dir && !f.children.length ? checked : undefined"
        :style="{ paddingLeft: (flat ? 0 : Math.min(f.depth, 6) * 19) + 'px' }"
        @click="open(f)"
      >
        <component
          v-if="!flat && f.children.length"
          :is="expanded.has(f.id) ? ChevronDown : ChevronRight"
          class="chev"
        />
        <span v-else-if="!flat" class="chev" />
        <component v-if="f.dir" :is="expanded.has(f.id) ? FolderOpen : Folder" class="folder" />
        <FileImage v-else-if="kind(f.name) === '图片'" class="picture" />
        <FileText v-else-if="kind(f.name) === '文本'" class="doc" />
        <File v-else class="doc" />
        <span class="crop">{{ flat ? f.path : f.name }}</span>
        <Eye class="peek" v-if="!f.dir" />
      </button>
      <span v-if="cross" class="crop muted source-name" :title="f.archive">{{ base(f.archive) }}</span>
      <span class="num">{{ bytes(f.size) }}</span>
    </div>
    <button class="more" v-if="rows.length > limit" @click="limit += 300">显示更多</button>
    <p v-if="!rows.length" class="pad muted">
      {{
        review
          ? '已移除全部项目，请返回列表继续选择。'
          : leaves.length
            ? '没有匹配的文件'
            : '没有可显示的条目'
      }}
    </p>
  </div>
  <footer class="actions">
    <div class="grow">
      <template v-if="chosen.length">
        已选 <b>{{ chosen.length }}</b> 项 · {{ bytes(chosenSize) }}
        <button v-if="!review" class="link" @click="review = true"><ListChecks />查看已选</button>
        <button class="link" @click="emit('mark', chosen, false)">清空</button>
        <small v-if="hiddenCount">含 {{ hiddenCount }} 个筛选外的项目</small>
        <small v-if="chosenSize > downloadLimit" class="failure"
          >超过 512 MiB，请分批下载或提取到 NAS</small
        >
      </template>
    </div>
    <button
      :disabled="locked || !chosen.length || chosenSize > downloadLimit"
      @click="emit('download', chosen)"
    >
      <Download />下载
    </button>
    <button
      class="primary"
      :disabled="locked || !(chosen.length || matched.length)"
      @click="emit('extract', chosen.length ? chosen : matched)"
    >
      <FolderInput />{{ chosen.length || review ? '提取所选' : filtering ? '提取匹配项' : '全部提取' }}
    </button>
  </footer>
</template>
