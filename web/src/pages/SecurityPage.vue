<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { FirewallRules as FirewallRulesData } from '../api/types'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import AttackersCard from './security/AttackersCard.vue'
import BanDialog from './security/BanDialog.vue'
import BansCard from './security/BansCard.vue'
import CloudflareBansCard from './security/CloudflareBansCard.vue'
import FirewallRules from './security/FirewallRules.vue'
import GuardCard from './security/GuardCard.vue'
import { canonicalAddr } from './security/net'

const route = useRoute()
const router = useRouter()
/** the caller's address, from the firewall rules: never offered for a ban */
const yourIp = ref('')
const banOpen = ref(false)
/** bumped when bans changed outside the attackers card (or on "Làm mới"): it reads its list again */
const attackersKey = ref(0)
/** the same for the banned list */
const bansKey = ref(0)
/** the same for the list of Cloudflare */
const cloudflareKey = ref(0)
const rules = ref<InstanceType<typeof FirewallRules> | null>(null)
const loading = ref(false)

async function refreshAll(): Promise<void> {
  attackersKey.value++
  bansKey.value++
  cloudflareKey.value++
  loading.value = true
  await rules.value?.reload()
  loading.value = false
}

// ---- tabs (?tab=attacks|bans|cloudflare; none = firewall) ----

const TABS = [
  { id: 'firewall', label: 'Tường lửa' },
  { id: 'attacks', label: 'IP đang tấn công' },
  { id: 'bans', label: 'IP bị chặn' },
  { id: 'cloudflare', label: 'Chặn ở Cloudflare' },
] as const
type TabId = (typeof TABS)[number]['id']

// The older links (/security#tan-cong, /security?ip=…) open "Tấn công" too.
const tab = computed<TabId>(() => {
  const q = String(route.query.tab ?? '')
  const found = TABS.find((t) => t.id === q)?.id
  if (found) return found
  return route.hash === '#tan-cong' || route.query.ip ? 'attacks' : 'firewall'
})

async function select(id: TabId): Promise<void> {
  if (id === tab.value) return
  const { ip: _ip, ...rest } = route.query
  await router.replace({ query: { ...rest, tab: id === 'firewall' ? undefined : id }, hash: '' })
}

const tablist = ref<HTMLElement | null>(null)

// Arrow keys move between tabs (roving tabindex), as in the ARIA tabs pattern.
async function onKeydown(e: KeyboardEvent): Promise<void> {
  const i = TABS.findIndex((t) => t.id === tab.value)
  let next = i
  if (e.key === 'ArrowRight') next = (i + 1) % TABS.length
  else if (e.key === 'ArrowLeft') next = (i - 1 + TABS.length) % TABS.length
  else if (e.key === 'Home') next = 0
  else if (e.key === 'End') next = TABS.length - 1
  else return
  e.preventDefault()
  await select(TABS[next].id)
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}

// ---- /security?tab=attacks&ip=… (from "Sự cố" and "Lưu lượng"): that address's detail ----

const detailIp = ref('')

watch(
  () => route.query.ip,
  (q) => {
    const ip = typeof q === 'string' ? q.trim() : ''
    if (ip) detailIp.value = canonicalAddr(ip) ?? ip
  },
  { immediate: true },
)

// Closed: the address leaves the address bar, so a reload does not reopen it.
watch(detailIp, (ip) => {
  if (ip || route.query.ip === undefined) return
  const { ip: _ip, ...rest } = route.query
  void router.replace({ query: { ...rest, tab: 'attacks' }, hash: '' })
})

function onRules(r: FirewallRulesData): void {
  yourIp.value = r.your_ip
}

function onBanned(): void {
  banOpen.value = false
  attackersKey.value++
  bansKey.value++
  cloudflareKey.value++
}

function onUnbannedThere(): void {
  attackersKey.value++
  bansKey.value++
}
</script>

<template>
  <div class="page">
    <PageHeader title="Bảo mật" description="Cổng nào mở ra Internet, ai được vào, ai đang tấn công và IP nào đang bị chặn.">
      <BaseButton :loading="loading" @click="refreshAll">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
      <BaseButton variant="primary" @click="banOpen = true">
        <template #icon><AppIcon name="ban" :size="14" /></template>
        Chặn IP
      </BaseButton>
    </PageHeader>

    <div ref="tablist" class="tabs" role="tablist" aria-label="Bảo mật" @keydown="onKeydown">
      <button
        v-for="t in TABS"
        :id="`sectab-${t.id}`"
        :key="t.id"
        type="button"
        class="tab"
        role="tab"
        :aria-selected="tab === t.id"
        :aria-controls="`secpanel-${t.id}`"
        :tabindex="tab === t.id ? 0 : -1"
        @click="select(t.id)"
      >
        {{ t.label }}
      </button>
    </div>

    <!-- all kept mounted (v-show): the rules give the caller's address that
         the attackers and ban dialogs refuse to ban, and an edited rule
         survives a look at another tab -->
    <div v-show="tab === 'firewall'" id="secpanel-firewall" role="tabpanel" aria-labelledby="sectab-firewall">
      <FirewallRules ref="rules" @loaded="onRules" />
    </div>

    <div v-show="tab === 'attacks'" id="secpanel-attacks" role="tabpanel" aria-labelledby="sectab-attacks">
      <div class="stack">
        <AttackersCard v-model:detail="detailIp" :your-ip="yourIp" :refresh-key="attackersKey" @changed="bansKey++" />
        <GuardCard />
      </div>
    </div>

    <div v-show="tab === 'bans'" id="secpanel-bans" role="tabpanel" aria-labelledby="sectab-bans">
      <BansCard :refresh-key="bansKey" @changed="attackersKey++" />
    </div>

    <!-- only while it is looked at: it asks again every few seconds -->
    <div v-if="tab === 'cloudflare'" id="secpanel-cloudflare" role="tabpanel" aria-labelledby="sectab-cloudflare">
      <CloudflareBansCard :refresh-key="cloudflareKey" @changed="onUnbannedThere" />
    </div>

    <BanDialog :open="banOpen" :your-ip="yourIp" @close="banOpen = false" @banned="onBanned" />
  </div>
</template>
