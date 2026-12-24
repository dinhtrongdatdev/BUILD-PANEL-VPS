<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'
import { api } from '../../api'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { toast } from '../../state/toast'
import { copyText, downloadText } from '../../utils/clipboard'
import { aiPrompt, apiMarkdown, apiOpenapi, langName, parseDocs, type CodeBlock } from './apiDocs'
import DocText from './DocText.vue'

// The remote API's documentation, for the person who writes the calling
// application and for the AI tool that does. The examples carry this
// panel's address and the chosen website, never a token.

const host = window.location.host
const siteId = useId()
const siteNames = ref<string[]>([])
const site = ref('')

onMounted(async () => {
  try {
    siteNames.value = (await api.sites()).sites.map((s) => s.name)
    site.value = siteNames.value[0] ?? ''
  } catch {
    // the examples keep their placeholder name
  }
})

const sections = computed(() => parseDocs(apiMarkdown(host, site.value)))
const at = ref(0)
const section = computed(() => sections.value[at.value])

const lang = ref('bash')
const shown = (codes: CodeBlock[]): CodeBlock => codes.find((c) => c.lang === lang.value) ?? codes[0]!

async function copy(text: string, done: string): Promise<void> {
  if (await copyText(text)) toast.success(done)
  else toast.error('Trình duyệt không cho sao chép. Hãy chọn và sao chép thủ công.')
}
const copyForAi = () =>
  copy(aiPrompt(host, site.value), 'Đã sao chép tài liệu kèm lời nhắn. Dán vào công cụ AI, đừng dán token.')
</script>

<template>
  <BaseCard title="Tài liệu API" subtitle="Cách gọi API từ ứng dụng của bạn, kèm bản để dán vào công cụ AI">
    <template #actions>
      <BaseButton size="sm" title="Tải tài liệu dạng Markdown" @click="downloadText('vpanel-api.md', apiMarkdown(host, site))">
        <template #icon><AppIcon name="download" :size="14" /></template>
        Markdown
      </BaseButton>
      <BaseButton size="sm" title="Tải file OpenAPI cho Postman và công cụ sinh mã" @click="downloadText('vpanel-openapi.json', apiOpenapi(host))">
        <template #icon><AppIcon name="download" :size="14" /></template>
        OpenAPI
      </BaseButton>
      <BaseButton size="sm" variant="primary" class="for-ai" @click="copyForAi">
        <template #icon><AppIcon name="copy" :size="14" /></template>
        Sao chép cho AI
      </BaseButton>
    </template>

    <div class="bar">
      <div class="seg" role="group" aria-label="Mục tài liệu">
        <button v-for="(s, i) in sections" :key="s.title" type="button" class="seg-btn" :aria-pressed="i === at" @click="at = i">
          {{ s.title }}
        </button>
      </div>
      <div v-if="siteNames.length" class="site">
        <label :for="siteId">Website trong ví dụ</label>
        <select :id="siteId" v-model="site" class="input">
          <option v-for="s in siteNames" :key="s" :value="s">{{ s }}</option>
        </select>
      </div>
    </div>

    <div v-if="section" class="doc">
      <template v-for="(b, i) in section.blocks" :key="`${at}-${i}`">
        <h3 v-if="b.kind === 'heading'"><DocText :text="b.text" /></h3>
        <p v-else-if="b.kind === 'text'"><DocText :text="b.text" /></p>
        <component :is="b.ordered ? 'ol' : 'ul'" v-else-if="b.kind === 'list'">
          <li v-for="(t, j) in b.items" :key="j"><DocText :text="t" /></li>
        </component>
        <div v-else-if="b.kind === 'table'" class="table-wrap" tabindex="0" role="region" aria-label="Bảng">
          <table class="table">
            <thead>
              <tr>
                <th v-for="(h, j) in b.head" :key="j" scope="col"><DocText :text="h" /></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(r, j) in b.rows" :key="j">
                <td v-for="(c, k) in r" :key="k" :class="{ short: k < r.length - 1 && c.length < 24 }"><DocText :text="c" /></td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else-if="b.kind === 'code'" class="code">
          <div class="code-head">
            <div v-if="b.codes.length > 1" class="seg" role="group" aria-label="Ngôn ngữ">
              <button
                v-for="c in b.codes"
                :key="c.lang"
                type="button"
                class="seg-btn"
                :aria-pressed="shown(b.codes).lang === c.lang"
                @click="lang = c.lang"
              >
                {{ langName(c.lang) }}
              </button>
            </div>
            <span v-else class="code-lang">{{ langName(b.codes[0]!.lang) }}</span>
            <BaseButton size="sm" @click="copy(shown(b.codes).text, 'Đã sao chép')">
              <template #icon><AppIcon name="copy" :size="14" /></template>
              Sao chép
            </BaseButton>
          </div>
          <pre tabindex="0">{{ shown(b.codes).text }}</pre>
        </div>
      </template>
    </div>
  </BaseCard>
</template>

<style scoped>
.bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 16px;
  margin-bottom: 14px;
}
.site {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.site label {
  white-space: nowrap;
}
.site .input {
  width: auto;
  max-width: 220px;
}
.doc {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 12px;
  line-height: 1.6;
}
.doc p,
.doc ul,
.doc ol {
  margin: 0;
  max-width: 82ch;
  overflow-wrap: anywhere;
}
.doc ul,
.doc ol {
  display: grid;
  gap: 6px;
  padding-left: 22px;
}
.doc h3 {
  margin: 10px 0 0;
  font-size: var(--fs-md, 1rem);
}
.doc h3:first-child {
  margin-top: 0;
}
.doc td {
  vertical-align: top;
  min-width: 180px;
  white-space: normal;
}
.doc td.short {
  min-width: 0;
  white-space: nowrap;
}
.code {
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface-2);
  overflow: hidden;
}
.code-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 8px 6px 12px;
  border-bottom: 1px solid var(--border);
}
.code-head .seg {
  margin-left: -6px;
}
.code-lang {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.code pre {
  margin: 0;
  max-height: 480px;
  overflow: auto;
  padding: 10px 12px;
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  line-height: 1.55;
}
@media (max-width: 719px) {
  .card :deep(.card-actions) {
    flex-wrap: wrap;
    overflow: visible;
  }
  .for-ai {
    order: -1;
  }
  .code-head {
    flex-wrap: wrap;
  }
}
</style>
