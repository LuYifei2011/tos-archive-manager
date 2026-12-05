<script setup>
import { ref, onMounted } from 'vue'
import { X } from '@lucide/vue'
defineProps({ title: String, wide: Boolean, locked: Boolean })
const emit = defineEmits(['close'])
const dialog = ref()
onMounted(() => dialog.value.showModal())
</script>
<template>
  <dialog
    ref="dialog"
    :class="{ large: wide }"
    :aria-label="title"
    @cancel.prevent="!locked && emit('close')"
  >
    <header>
      <strong>{{ title }}</strong
      ><button :disabled="locked" class="icon quiet" aria-label="关闭" @click="emit('close')">
        <X />
      </button>
    </header>
    <slot />
  </dialog>
</template>
