<script setup lang="ts">
import { FitAddon } from '@xterm/addon-fit'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { api } from '../../api'
import { requestElevation } from '../../state/elevate'
import { toast } from '../../state/toast'
import { withCspSafeStyles, type CspStyles } from './cspStyles'

// One terminal: xterm.js in the page, a websocket to the panel, a root shell
// on the VPS. Every websocket message is one frame: a type byte and its
// payload (see internal/term on the server). The page sends Input and
// Resize; the panel sends Hello once, Output, and Exit or Error last.
// Unmounting closes the socket, which makes the panel hang up the shell.

export type TermStatus = 'idle' | 'connecting' | 'open' | 'closed'

const emit = defineEmits<{
  status: [status: TermStatus, detail: string]
}>()

const INPUT = 0x69 // i
const RESIZE = 0x72 // r
const OUTPUT = 0x6f // o
const HELLO = 0x68 // h
const EXIT = 0x78 // x
const ERROR = 0x65 // e
/** largest piece of input in one frame (the server takes up to 64 KiB) */
const CHUNK = 32 * 1024

const host = ref<HTMLElement | null>(null)
let term: Terminal | null = null
let fit: FitAddon | null = null
let styles: CspStyles | null = null
let socket: WebSocket | null = null
let observer: ResizeObserver | null = null
let resizeFrame = 0
const encoder = new TextEncoder()
const decoder = new TextDecoder()

const status = ref<TermStatus>('idle')
const sessionId = ref('')

function setStatus(s: TermStatus, detail = ''): void {
  status.value = s
  emit('status', s, detail)
}

function frame(type: number, payload: Uint8Array): Uint8Array<ArrayBuffer> {
  const b = new Uint8Array(1 + payload.length)
  b[0] = type
  b.set(payload, 1)
  return b
}

function send(type: number, payload: Uint8Array): void {
  if (socket?.readyState === WebSocket.OPEN) socket.send(frame(type, payload))
}

function sendInput(text: string): void {
  const bytes = encoder.encode(text)
  for (let i = 0; i < bytes.length; i += CHUNK) send(INPUT, bytes.subarray(i, i + CHUNK))
}

function sendSize(): void {
  if (!term) return
  const p = new Uint8Array(4)
  const v = new DataView(p.buffer)
  v.setUint16(0, term.cols)
  v.setUint16(2, term.rows)
  send(RESIZE, p)
}

function note(text: string): void {
  term?.write(`\r\n\x1b[2m[${text}]\x1b[0m\r\n`)
}

/** Opens a new session (the previous one, if any, is closed first). */
function connect(): void {
  if (!term) return
  disconnect()
  term.reset()
  fit?.fit()
  sessionId.value = ''
  setStatus('connecting')
  const ws = new WebSocket(api.terminalSocketUrl(term.cols, term.rows), 'vpanel.term')
  ws.binaryType = 'arraybuffer'
  socket = ws
  let ended = false

  ws.onmessage = (ev: MessageEvent) => {
    if (socket !== ws || !(ev.data instanceof ArrayBuffer)) return
    const data = new Uint8Array(ev.data)
    if (data.length === 0) return
    const payload = data.subarray(1)
    switch (data[0]) {
      case OUTPUT:
        term?.write(payload)
        break
      case HELLO:
        try {
          sessionId.value = String((JSON.parse(decoder.decode(payload)) as { id?: unknown }).id ?? '')
        } catch {
          sessionId.value = ''
        }
        setStatus('open', sessionId.value)
        sendSize()
        term?.focus()
        break
      case EXIT: {
        ended = true
        const why = decoder.decode(payload) || 'Phiên đã đóng'
        note(`Phiên đã đóng: ${why}`)
        setStatus('closed', why)
        break
      }
      case ERROR:
        ended = true
        void refused(payload)
        break
    }
  }
  ws.onclose = () => {
    if (socket !== ws) return
    socket = null
    if (!ended) {
      note('Mất kết nối tới panel')
      setStatus('closed', 'Mất kết nối tới panel')
    }
  }
}

/** The panel would not open a session: say why, or ask for 2FA and retry. */
async function refused(payload: Uint8Array): Promise<void> {
  let code = ''
  let message = 'Không mở được terminal'
  try {
    const e = JSON.parse(decoder.decode(payload)) as { code?: unknown; message?: unknown }
    if (typeof e.code === 'string') code = e.code
    if (typeof e.message === 'string' && e.message) message = e.message
  } catch {
    // keep the generic text
  }
  if (code === 'elevation_required') {
    setStatus('connecting', 'Chờ xác nhận 2FA')
    if (await requestElevation()) {
      connect()
      return
    }
    message = 'Đã hủy xác nhận 2FA'
  } else if (code === 'unauthorized') {
    // Any API call now answers 401, which signs the page out properly.
    void api.terminalSessions().catch(() => {})
  }
  note(message)
  setStatus('closed', message)
}

function disconnect(): void {
  const ws = socket
  socket = null
  if (ws && ws.readyState <= WebSocket.OPEN) ws.close(1000)
}

async function copy(): Promise<void> {
  const text = term?.getSelection() ?? ''
  if (!text) {
    toast.info('Bôi đen đoạn chữ trong terminal trước khi sao chép')
    return
  }
  try {
    await navigator.clipboard.writeText(text)
    toast.success('Đã sao chép')
  } catch {
    toast.error('Trình duyệt không cho ghi vào clipboard')
  }
  term?.focus()
}

async function paste(): Promise<void> {
  try {
    const text = await navigator.clipboard.readText()
    if (text) term?.paste(text)
  } catch {
    toast.error('Trình duyệt chặn đọc clipboard. Hãy bấm vào terminal rồi dùng Ctrl+V (hoặc ⌘V).')
  }
  term?.focus()
}

function focus(): void {
  term?.focus()
}

/** Refits after the container changed size outside a resize event. */
function refit(): void {
  fit?.fit()
}

onMounted(() => {
  const el = host.value
  if (!el) return
  styles = withCspSafeStyles(() => {
    term = new Terminal({
      cursorBlink: true,
      fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace',
      fontSize: 14,
      lineHeight: 1.15,
      scrollback: 5000,
      allowProposedApi: false,
      theme: {
        background: '#0f1419',
        foreground: '#e6e6e6',
        cursor: '#e6e6e6',
        selectionBackground: '#3a4a5f',
      },
    })
    fit = new FitAddon()
    term.loadAddon(fit)
    term.open(el)
  })
  const t = term as Terminal | null
  if (!t) return
  fit?.fit()

  t.onData(sendInput)
  t.onBinary((s) => {
    const b = new Uint8Array(s.length)
    for (let i = 0; i < s.length; i++) b[i] = s.charCodeAt(i) & 0xff
    send(INPUT, b)
  })
  t.onResize(sendSize)
  // Ctrl+C copies when something is selected (otherwise it interrupts, as
  // in any terminal); Ctrl+Shift+C always copies. Ctrl+V and Ctrl+Shift+V
  // are left to the browser, whose paste event xterm turns into input.
  t.attachCustomKeyEventHandler((e) => {
    if (e.type !== 'keydown' || !e.ctrlKey || e.altKey || e.metaKey) return true
    if (e.code === 'KeyC' && (e.shiftKey || t.hasSelection())) {
      e.preventDefault()
      void copy()
      t.clearSelection()
      return false
    }
    if (e.code === 'KeyV') return false
    return true
  })

  observer = new ResizeObserver(() => {
    cancelAnimationFrame(resizeFrame)
    resizeFrame = requestAnimationFrame(() => fit?.fit())
  })
  observer.observe(el)
})

onBeforeUnmount(() => {
  cancelAnimationFrame(resizeFrame)
  observer?.disconnect()
  disconnect()
  term?.dispose()
  term = null
  styles?.dispose()
})

defineExpose({ connect, disconnect, copy, paste, focus, refit, status, sessionId })
</script>

<template>
  <div ref="host" class="term-host" />
</template>

<style scoped>
.term-host {
  width: 100%;
  height: 100%;
  min-height: 0;
  padding: 8px 0 0 10px;
  background: #0f1419;
}
.term-host :deep(.xterm) {
  height: 100%;
}
</style>
