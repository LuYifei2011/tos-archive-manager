<script setup>
import { computed, ref, watch } from 'vue'
import { FolderInput, Search, CircleAlert } from '@lucide/vue'
import { base, bytes } from './data'
const props = defineProps({
  plans: Array,
  destination: String,
  finished: Boolean,
  strip: Boolean,
  locked: Boolean,
})
defineEmits(['close', 'back', 'confirm'])
const term = ref(''),
  conflictsOnly = ref(false),
  limit = ref(300),
  results = ref()
const errors = computed(() => props.plans.filter((s) => s.error))
const wrappers = computed(() => props.plans.filter((s) => !s.error && s.wrapper))
const mapped = computed(() =>
  props.plans.flatMap((s) => {
    const source = base(s.path)
    return s.error ? [] : (s.entries || []).map((e) => ({ ...e, source }))
  }),
)
const usable = computed(() => mapped.value.filter((e) => e.target))
const total = computed(() => bytes(usable.value.reduce((sum, e) => sum + e.size, 0)))
const conflicts = computed(() => mapped.value.filter((e) => e.conflict))
const skipped = computed(() => mapped.value.length - usable.value.length)
const query = computed(() => term.value.trim().toLowerCase())
const filtered = computed(() => {
  const items = conflictsOnly.value ? conflicts.value : mapped.value
  const text = query.value
  if (!text) return items
  return items.filter((e) => [e.source, e.path, e.target].some((p) => p.toLowerCase().includes(text)))
})
watch(
  () => props.plans,
  () => {
    term.value = ''
    conflictsOnly.value = false
  },
)
watch([query, conflictsOnly, () => props.plans], () => {
  limit.value = 300
  if (results.value) results.value.scrollTop = 0
})
</script>
<template>
  <div class="pad plan-summary">
    <strong
      ><FolderInput /><span class="wrap">{{ destination }}</span></strong
    >
    <p>
      {{ finished ? '已提取' : '准备提取' }} {{ usable.length }} 项 · {{ total }}
      <span v-if="conflicts.length" class="conflict-text">
        · {{ skipped ? '因重名跳过' : '重名自动编号' }} {{ conflicts.length }} 项</span
      >
      <span v-if="errors.length" class="failure">
        · {{ errors.length }} 个包{{ finished ? '未提取' : '将跳过' }}</span
      >
    </p>
  </div>
  <div class="tools plan-tools" v-if="mapped.length">
    <label class="search"
      ><Search /><input
        v-model="term"
        type="search"
        aria-label="搜索解压路径"
        placeholder="搜索来源、包内路径或最终路径"
    /></label>
    <label v-if="conflicts.length" class="conflict-text"
      ><input type="checkbox" v-model="conflictsOnly" />仅看重名</label
    >
  </div>
  <div
    class="scroll plan-results"
    ref="results"
    :class="{ 'has-entries': mapped.length, compact: mapped.length <= 3 }"
  >
    <p class="alert" v-for="p in errors" :key="p.path">
      <CircleAlert /> {{ base(p.path) }} · {{ p.error }}
    </p>
    <details class="hint" v-if="wrappers.length" :key="finished">
      <summary>{{ strip ? '移除' : '保留' }} {{ wrappers.length }} 个包的外层目录</summary>
      <p v-for="p in wrappers" :key="p.path">{{ base(p.path) }} · {{ p.wrapper }}</p>
    </details>
    <template v-if="mapped.length">
      <div class="mapgrid colhead"><span>来源 / 包内路径</span><span>最终相对路径</span></div>
      <div class="mapgrid fileline" v-for="e in filtered.slice(0, limit)" :key="e.source + '/' + e.path">
        <div>
          <small>{{ e.source }}</small
          >{{ e.path }}
        </div>
        <div :class="{ changed: e.conflict }">
          {{ e.target || '跳过'
          }}<small v-if="e.conflict">{{ e.target ? '重名 · 已编号' : '重名' }}</small>
        </div>
      </div>
      <button class="more" v-if="filtered.length > limit" @click="limit += 300">显示更多</button>
      <p v-if="!filtered.length" class="pad muted">没有匹配的路径</p>
    </template>
    <p v-else class="pad muted">
      {{ finished ? '没有写入文件或目录。' : '没有可提取的项目，请返回调整。' }}
    </p>
  </div>
  <footer>
    <span class="muted grow" v-if="query || conflictsOnly" role="status">
      显示 {{ filtered.length }} / {{ mapped.length }} 项{{
        finished ? '' : '，确认将提取全部 ' + usable.length + ' 项'
      }}
    </span>
    <template v-if="!finished">
      <button :disabled="locked" @click="$emit('back')">返回调整</button>
      <button class="primary" :disabled="locked || !usable.length" @click="$emit('confirm')">
        确认提取
      </button>
    </template>
    <button v-else @click="$emit('close')">完成</button>
  </footer>
</template>
