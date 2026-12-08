<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, useId, watch } from 'vue'
import { isTopModal, popModal, pushModal } from '../../composables/modalStack'
import AppIcon from './AppIcon.vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    title: string
    /** `full` fills the window (an editor); its body is a flex column */
    size?: 'sm' | 'md' | 'lg' | 'full'
    /** false while an action is running: Esc, backdrop and the close button are ignored */
    dismissible?: boolean
    closeOnBackdrop?: boolean
    /** false where Esc belongs to the content (an editor closing its own search box) */
    closeOnEsc?: boolean
  }>(),
  { size: 'sm', dismissible: true, closeOnBackdrop: true, closeOnEsc: true },
)
const emit = defineEmits<{ close: [] }>()

const panel = ref<HTMLElement | null>(null)
const titleId = useId()
const key = Symbol('modal')
/** position in the stack of open modals; a later one is painted above an earlier one */
const layer = ref(1)
let active = false
let restoreTo: HTMLElement | null = null

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'

function focusables(): HTMLElement[] {
  const root = panel.value
  if (!root) return []
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter((el) => el.getClientRects().length > 0)
}

function requestClose(): void {
  if (props.dismissible) emit('close')
}

// Document-level so it also works when focus has slipped out of the panel.
function onKeydown(e: KeyboardEvent): void {
  if (!isTopModal(key)) return
  if (e.key === 'Escape') {
    if (!props.closeOnEsc) return
    e.preventDefault()
    requestClose()
    return
  }
  if (e.key !== 'Tab') return
  const root = panel.value
  if (!root) return
  const items = focusables()
  const current = document.activeElement
  if (items.length === 0) {
    e.preventDefault()
    root.focus()
  } else if (!root.contains(current)) {
    e.preventDefault()
    items[0].focus()
  } else if (e.shiftKey && (current === items[0] || current === root)) {
    e.preventDefault()
    items[items.length - 1].focus()
  } else if (!e.shiftKey && current === items[items.length - 1]) {
    e.preventDefault()
    items[0].focus()
  }
}

function activate(): void {
  if (active) return
  active = true
  restoreTo = document.activeElement instanceof HTMLElement ? document.activeElement : null
  layer.value = pushModal(key)
  document.addEventListener('keydown', onKeydown)
}

function deactivate(): void {
  if (!active) return
  active = false
  document.removeEventListener('keydown', onKeydown)
  popModal(key)
  const target = restoreTo
  restoreTo = null
  // After popModal() the app is interactive again, so focus can go back.
  if (target?.isConnected) target.focus()
}

async function focusInitial(): Promise<void> {
  await nextTick()
  const root = panel.value
  if (!root || !active) return
  const preferred =
    root.querySelector<HTMLElement>('[data-autofocus]') ??
    root.querySelector<HTMLElement>('.modal-body input, .modal-body textarea, .modal-body select') ??
    root.querySelector<HTMLElement>('.modal-foot button:not([disabled])')
  // preventScroll: a dialog taller than the screen opens at its top, not
  // scrolled down to the focused button of its footer
  ;(preferred ?? root).focus({ preventScroll: true })
}

watch(
  () => props.open,
  (open) => {
    if (open) {
      activate()
      void focusInitial()
    } else {
      deactivate()
    }
  },
  { immediate: true },
)

onBeforeUnmount(deactivate)
</script>

<template>
  <Teleport to="body">
    <Transition name="modal">
      <div
        v-if="open"
        class="modal-backdrop"
        :style="{ zIndex: 200 + layer }"
        @mousedown.self="closeOnBackdrop && requestClose()"
      >
        <div
          ref="panel"
          class="modal"
          :class="`modal-${size}`"
          role="dialog"
          aria-modal="true"
          :aria-labelledby="titleId"
          tabindex="-1"
        >
          <header class="modal-head">
            <h2 :id="titleId" class="modal-title">{{ title }}</h2>
            <button type="button" class="icon-btn" aria-label="Đóng" :disabled="!dismissible" @click="requestClose">
              <AppIcon name="close" />
            </button>
          </header>
          <div class="modal-body"><slot /></div>
          <footer v-if="$slots.footer" class="modal-foot"><slot name="footer" /></footer>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
