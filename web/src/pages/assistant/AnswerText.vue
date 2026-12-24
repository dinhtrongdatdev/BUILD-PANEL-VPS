<script setup lang="ts">
import { computed } from 'vue'

// What the model wrote, with the little formatting it uses: paragraphs,
// lists, **bold** and `code`. Everything is put in as text: no HTML, and no
// links or pictures, which could carry data out to whoever wrote a log line
// the model read.
const props = defineProps<{ text: string }>()

interface Bit {
  text: string
  kind: '' | 'b' | 'code'
}
interface Block {
  list: '' | 'ul' | 'ol'
  lines: Bit[][]
}

function bits(s: string): Bit[] {
  return s
    .split(/(\*\*[^*]+\*\*|`[^`]+`)/)
    .filter(Boolean)
    .map((t) =>
      t.startsWith('**') && t.endsWith('**') && t.length > 4
        ? { text: t.slice(2, -2), kind: 'b' }
        : t.startsWith('`') && t.endsWith('`') && t.length > 2
          ? { text: t.slice(1, -1), kind: 'code' }
          : { text: t, kind: '' },
    )
}

const blocks = computed<Block[]>(() => {
  const out: Block[] = []
  let open = false
  for (const raw of props.text.split('\n')) {
    const line = raw.trim()
    if (!line || /^([-*_]\s*){3,}$/.test(line)) {
      open = false
      continue
    }
    const item = /^(?:([-*•])|\d{1,2}[.)])\s+(.*)$/.exec(line)
    const list = item ? (item[1] ? 'ul' : 'ol') : ''
    const text = item ? item[2] : line.replace(/^#{1,6}\s+/, '')
    const last = out[out.length - 1]
    if (list && last?.list === list) last.lines.push(bits(text))
    else if (!list && open && last && !last.list) last.lines.push(bits(text))
    else out.push({ list, lines: [bits(text)] })
    open = true
  }
  return out
})
</script>

<template>
  <div class="answer">
    <component :is="b.list || 'p'" v-for="(b, i) in blocks" :key="i">
      <component :is="b.list ? 'li' : 'span'" v-for="(l, j) in b.lines" :key="j" :class="{ line: !b.list }">
        <template v-for="(t, k) in l" :key="k">
          <strong v-if="t.kind === 'b'">{{ t.text }}</strong>
          <code v-else-if="t.kind === 'code'">{{ t.text }}</code>
          <template v-else>{{ t.text }}</template>
        </template>
      </component>
    </component>
  </div>
</template>

<style scoped>
.answer {
  display: grid;
  gap: 10px;
  max-width: 68ch;
  font-size: var(--fs-md);
  line-height: 1.6;
  overflow-wrap: anywhere;
}
.line {
  display: block;
}
ul,
ol {
  display: grid;
  gap: 4px;
  margin: 0;
  padding-left: 22px;
}
code {
  padding: 1px 5px;
  border-radius: var(--radius-sm);
  background: var(--surface-3);
  font-family: var(--font-mono);
  font-size: 0.92em;
}
</style>
