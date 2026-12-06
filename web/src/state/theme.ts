// Light/dark theme: follows the OS until the user picks one; the choice (and
// only that) is kept in localStorage. Applied as data-theme on <html>.

import { ref } from 'vue'

export type Theme = 'light' | 'dark'

const KEY = 'vpanel.theme'
const media = window.matchMedia('(prefers-color-scheme: dark)')

function stored(): Theme | null {
  try {
    const v = localStorage.getItem(KEY)
    return v === 'light' || v === 'dark' ? v : null
  } catch {
    return null
  }
}

export const theme = ref<Theme>('light')

function apply(t: Theme): void {
  // Attribute first, so watchers of `theme` already read the new CSS variables.
  document.documentElement.dataset.theme = t
  theme.value = t
}

export function initTheme(): void {
  apply(stored() ?? (media.matches ? 'dark' : 'light'))
  media.addEventListener('change', (e) => {
    if (!stored()) apply(e.matches ? 'dark' : 'light')
  })
}

export function toggleTheme(): void {
  const next: Theme = theme.value === 'dark' ? 'light' : 'dark'
  try {
    localStorage.setItem(KEY, next)
  } catch {
    // Storage unavailable: the choice lasts for this page load only.
  }
  apply(next)
}
