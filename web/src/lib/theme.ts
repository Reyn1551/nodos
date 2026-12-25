import { useSyncExternalStore } from 'react'

export type ThemeChoice = 'auto' | 'light' | 'dark'

const KEY = 'nodos_theme' // also read by public/theme.js
const media = window.matchMedia('(prefers-color-scheme: dark)')
const listeners = new Set<() => void>()

let choice: ThemeChoice = read()

function read(): ThemeChoice {
  try {
    const v = localStorage.getItem(KEY)
    return v === 'light' || v === 'dark' ? v : 'auto'
  } catch {
    return 'auto'
  }
}

function apply() {
  document.documentElement.dataset.theme = choice === 'dark' || (choice === 'auto' && media.matches) ? 'dark' : 'light'
  listeners.forEach((fn) => fn())
}

media.addEventListener('change', apply)

export function setTheme(next: ThemeChoice) {
  choice = next
  try {
    if (next === 'auto') localStorage.removeItem(KEY)
    else localStorage.setItem(KEY, next)
  } catch {
    // Without storage the choice still holds until the page is closed.
  }
  apply()
}

export function useTheme(): { choice: ThemeChoice; dark: boolean } {
  const snapshot = useSyncExternalStore(
    (fn) => {
      listeners.add(fn)
      return () => listeners.delete(fn)
    },
    () => `${choice}|${document.documentElement.dataset.theme}`
  )
  const [c, resolved] = snapshot.split('|')
  return { choice: c as ThemeChoice, dark: resolved === 'dark' }
}
