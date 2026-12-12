// xterm.js writes part of its CSS (cell size, theme colours, scrollbar) into
// <style> elements it creates at runtime. The panel's Content-Security-Policy
// allows only stylesheets served from the panel itself, so the browser would
// ignore those rules and the terminal would render broken.
//
// Rather than loosen the policy for the whole panel, every <style> element
// asked for while `fn` runs is replaced by a hidden placeholder whose
// textContent feeds a constructable stylesheet (document.adoptedStyleSheets):
// stylesheets built through the CSSOM are not inline styles and the policy
// does not block them.

export interface CspStyles {
  /** Removes the stylesheets again (call when the terminal is disposed). */
  dispose: () => void
}

export function withCspSafeStyles(fn: () => void): CspStyles {
  const sheets: CSSStyleSheet[] = []
  const original = document.createElement
  const adopt = (el: HTMLElement): void => {
    const sheet = new CSSStyleSheet()
    sheets.push(sheet)
    document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet]
    let text = ''
    Object.defineProperty(el, 'textContent', {
      configurable: true,
      get: () => text,
      set: (v: unknown) => {
        text = v == null ? '' : String(v)
        sheet.replaceSync(text)
      },
    })
  }
  document.createElement = function (this: Document, tag: string, options?: ElementCreationOptions) {
    if (tag.toLowerCase() !== 'style') return original.call(this, tag, options)
    // Not a real <style>: even an empty one counts as an inline style the
    // policy reports. A hidden placeholder takes its place in the DOM.
    const el = original.call(this, 'vpanel-style')
    el.hidden = true
    adopt(el)
    return el
  } as typeof document.createElement
  try {
    fn()
  } finally {
    document.createElement = original
  }
  return {
    dispose: () => {
      document.adoptedStyleSheets = document.adoptedStyleSheets.filter((s) => !sheets.includes(s))
      sheets.length = 0
    },
  }
}
