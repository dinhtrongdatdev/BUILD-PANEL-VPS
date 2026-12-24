<script setup lang="ts">
import { computed } from 'vue'
import { spans } from './apiDocs'

// One line of the API documentation with its inline code and bold words.
const props = defineProps<{ text: string }>()
const parts = computed(() => spans(props.text))
</script>

<template>
  <template v-for="(s, i) in parts" :key="i"
    ><code v-if="s.kind === 'code'">{{ s.text }}</code
    ><strong v-else-if="s.kind === 'strong'"><DocText :text="s.text" /></strong
    ><template v-else>{{ s.text }}</template></template
  >
</template>
