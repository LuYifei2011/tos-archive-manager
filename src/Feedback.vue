<script setup>
import { AlertCircle, LoaderCircle, X } from '@lucide/vue'
defineProps({ busy: String, error: String, id: String })
defineEmits(['dismiss', 'cancel'])
</script>
<template>
  <div v-if="busy" class="loading">
    <div class="progress">
      <LoaderCircle class="spin" aria-hidden="true" />
      <span role="status" class="crop" :title="busy">{{ busy }}</span>
      <button class="link" :style="{ visibility: id ? 'visible' : 'hidden' }" @click="$emit('cancel')">
        取消任务
      </button>
    </div>
  </div>
  <div v-if="error" class="banner alert" role="alert">
    <AlertCircle /><span>{{ error }}</span
    ><button class="icon quiet" aria-label="忽略提示" @click="$emit('dismiss')"><X /></button>
  </div>
</template>
