<script setup>
import { ref } from 'vue'
import {
  Plus,
  Archive,
  FolderOutput,
  FolderOpen,
  Trash2,
  Square,
  ShieldCheck,
  CircleAlert,
  Check,
  ArrowRight,
} from '@lucide/vue'
import { clock } from './data'
defineProps({ watches: Array, busy: Boolean })
defineEmits(['add', 'stop', 'open', 'verify', 'manual'])
const expanded = ref(new Set())
function toggle(id) {
  if (expanded.value.has(id)) expanded.value.delete(id)
  else expanded.value.add(id)
}
</script>
<template>
  <section>
    <div class="empty" v-if="!watches.length">
      <h2>自动归档或解压</h2>
      <p>监控目录变化，保存项目快照或解压新收到的文件。</p>
      <button class="primary" @click="$emit('add')"><Plus />新建监控</button>
    </div>
    <template v-else>
      <header class="watchhead">
        <span class="grow muted">{{ watches.length }} 条监控</span>
        <button class="primary" :disabled="busy" @click="$emit('add')"><Plus />新建监控</button>
      </header>
      <div class="scroll watchbody">
        <article class="monitor" v-for="m in watches" :key="m.id">
          <div class="row wrap">
            <b class="row">
              <FolderOutput v-if="m.mode === 'extract'" /><Archive v-else />
              {{ m.mode === 'extract' ? '监控解压' : '监控归档' }}
            </b>
            <span class="badge" :class="{ on: !m.stopped }">{{ m.stopped ? '已停止' : '监控中' }}</span>
            <span class="grow"></span>
            <template v-if="m.last && m.mode !== 'extract'">
              <button :disabled="busy" @click="$emit('open', m.parent + '/' + m.last)">
                <FolderOpen />最新快照
              </button>
              <button
                :disabled="busy"
                @click="$emit('verify', m.parent + '/' + m.last + '/' + m.last + '.zip')"
              >
                <ShieldCheck />核验与变更
              </button>
            </template>
            <button @click="$emit('stop', m.id)">
              <Trash2 v-if="m.stopped" /><Square v-else />{{ m.stopped ? '移除记录' : '停止' }}
            </button>
          </div>
          <p class="wrap">{{ m.source }} <ArrowRight class="muted" /> {{ m.parent }}</p>
          <div class="row wrap muted watchmeta">
            <span>每 {{ m.interval }} 秒</span>
            <span v-if="m.checked && !m.checked.startsWith('0001')"
              >最近扫描 {{ clock(m.checked) }}</span
            >
            <span>{{ m.mode === 'extract' ? '已解压' : '已生成' }} {{ m.count }} / {{ m.limit }}</span>
            <span class="failure" v-if="m.failed">失败 {{ m.failed }} 次</span>
            <span class="watchstatus">{{ m.message }}</span>
          </div>
          <div v-if="m.results?.length" class="results">
            <div class="outcome" v-for="item in m.results.slice(0, expanded.has(m.id) ? 20 : 1)">
              <CircleAlert v-if="item.error" class="failure" />
              <Check v-else class="success" />
              <time class="muted" :title="new Date(item.time).toLocaleString()">{{
                clock(item.time)
              }}</time>
              <span class="wrap">{{ item.name }}</span>
              <div v-if="item.error" class="failure wrap">
                {{ item.error }}
                <button
                  class="link"
                  :disabled="busy"
                  @click="$emit('manual', m.source + '/' + item.name, m.parent)"
                >
                  手动提取
                </button>
              </div>
              <span v-else class="wrap">{{ m.parent }}/{{ item.output }}</span>
            </div>
            <button
              v-if="m.results.length > 1"
              class="link"
              :aria-expanded="expanded.has(m.id)"
              @click="toggle(m.id)"
            >
              {{ expanded.has(m.id) ? '收起' : '更多记录' }} · {{ m.results.length }}
            </button>
          </div>
        </article>
      </div>
    </template>
  </section>
</template>
