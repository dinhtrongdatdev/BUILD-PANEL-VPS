// Tracks open modals so that only the top one reacts to the keyboard, and the
// app behind them is inert (unfocusable, hidden from assistive tech) and does
// not scroll. Modals are teleported to <body>, outside #app.

const stack: symbol[] = []

function sync(): void {
  const open = stack.length > 0
  const app = document.getElementById('app')
  if (app) app.inert = open
  document.documentElement.classList.toggle('modal-open', open)
}

export function pushModal(id: symbol): void {
  stack.push(id)
  sync()
}

export function popModal(id: symbol): void {
  const i = stack.lastIndexOf(id)
  if (i >= 0) stack.splice(i, 1)
  sync()
}

export function isTopModal(id: symbol): boolean {
  return stack[stack.length - 1] === id
}
