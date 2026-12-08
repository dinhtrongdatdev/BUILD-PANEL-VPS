<script setup lang="ts">
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands'
import {
  bracketMatching,
  HighlightStyle,
  indentOnInput,
  indentUnit,
  StreamLanguage,
  syntaxHighlighting,
} from '@codemirror/language'
import { highlightSelectionMatches, search, searchKeymap } from '@codemirror/search'
import { Compartment, EditorState, type Extension, type Text } from '@codemirror/state'
import {
  drawSelection,
  EditorView,
  highlightActiveLine,
  highlightActiveLineGutter,
  keymap,
  lineNumbers,
} from '@codemirror/view'
import { tags as t } from '@lezer/highlight'
import { onBeforeUnmount, onMounted, ref } from 'vue'

// CodeMirror 6, in its own lazy chunk. It writes its styles at run time; in a
// document that would be a <style> element, which the panel's CSP
// (style-src 'self') refuses. Inside a shadow root CodeMirror uses a
// constructable stylesheet (adoptedStyleSheets) instead, which CSP allows, so
// the editor is mounted in one. Colours come from the app's CSS variables,
// which inherit through the shadow boundary, so both themes just work.
// `autofocus` false: embedded in a page (a service's extra configuration)
// rather than opened on purpose in the editor dialog.
const props = withDefaults(defineProps<{ doc: string; filename: string; autofocus?: boolean }>(), { autofocus: true })
const emit = defineEmits<{ dirty: [dirty: boolean] }>()

const host = ref<HTMLElement | null>(null)
let view: EditorView | null = null
/** the text as last loaded or saved */
let saved: Text | null = null
let wasDirty = false
const language = new Compartment()

const theme = EditorView.theme({
  '&': { height: '100%', fontSize: '13px', color: 'var(--text)', backgroundColor: 'var(--surface)' },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': { fontFamily: 'var(--font-mono)', lineHeight: '1.55', overflow: 'auto' },
  '.cm-content': { caretColor: 'var(--text)', padding: '8px 0' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--text)' },
  '.cm-gutters': {
    backgroundColor: 'var(--surface-2)',
    color: 'var(--text-3)',
    border: 'none',
    borderRight: '1px solid var(--border)',
  },
  '.cm-lineNumbers .cm-gutterElement': { padding: '0 10px 0 14px', minWidth: '32px' },
  '.cm-activeLine': { backgroundColor: 'color-mix(in srgb, var(--accent) 6%, transparent)' },
  '.cm-activeLineGutter': { backgroundColor: 'var(--surface-3)', color: 'var(--text)' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground': {
    backgroundColor: 'color-mix(in srgb, var(--accent) 24%, transparent)',
  },
  '.cm-selectionMatch': { backgroundColor: 'color-mix(in srgb, var(--accent) 14%, transparent)' },
  '.cm-searchMatch': { backgroundColor: 'var(--warn-soft)', outline: '1px solid var(--warn-border)' },
  '.cm-searchMatch.cm-searchMatch-selected': { backgroundColor: 'color-mix(in srgb, var(--warn) 35%, transparent)' },
  '&.cm-focused .cm-matchingBracket': {
    backgroundColor: 'color-mix(in srgb, var(--accent) 22%, transparent)',
    outline: '1px solid var(--accent-border)',
  },
  '.cm-panels': { backgroundColor: 'var(--surface-2)', color: 'var(--text)', fontFamily: 'var(--font-sans)' },
  '.cm-panels.cm-panels-top': { borderBottom: '1px solid var(--border)' },
  '.cm-panel.cm-search': { padding: '6px 10px' },
  '.cm-textfield': {
    backgroundColor: 'var(--surface)',
    color: 'var(--text)',
    border: '1px solid var(--border-strong)',
    borderRadius: '4px',
    fontSize: '13px',
  },
  '.cm-button': {
    backgroundImage: 'none',
    backgroundColor: 'var(--surface)',
    color: 'var(--text)',
    border: '1px solid var(--border-strong)',
    borderRadius: '4px',
    fontSize: '13px',
  },
  '.cm-panel.cm-search [name=close]': { color: 'var(--text-2)', fontSize: '18px', cursor: 'pointer' },
})

const highlight = HighlightStyle.define([
  { tag: [t.keyword, t.operatorKeyword, t.modifier, t.controlKeyword, t.definitionKeyword, t.moduleKeyword], color: 'var(--code-keyword)' },
  { tag: [t.string, t.special(t.string), t.regexp, t.character, t.attributeValue], color: 'var(--code-string)' },
  { tag: [t.number, t.bool, t.null, t.atom, t.unit], color: 'var(--code-number)' },
  { tag: [t.comment, t.meta, t.processingInstruction], color: 'var(--code-comment)', fontStyle: 'italic' },
  { tag: [t.function(t.variableName), t.function(t.propertyName), t.propertyName, t.attributeName, t.labelName], color: 'var(--code-name)' },
  { tag: [t.typeName, t.className, t.namespace, t.tagName, t.heading], color: 'var(--code-type)' },
  { tag: t.heading, fontWeight: '600' },
  { tag: t.strong, fontWeight: '600' },
  { tag: t.emphasis, fontStyle: 'italic' },
  { tag: [t.link, t.url], color: 'var(--code-name)', textDecoration: 'underline' },
  { tag: t.invalid, color: 'var(--danger)' },
])

/** The language pack for a file name, each in its own chunk; null = plain text (.env, .ini, unknown). */
async function languageFor(filename: string): Promise<Extension | null> {
  const name = filename.toLowerCase()
  const ext = name.includes('.') ? name.slice(name.lastIndexOf('.') + 1) : name
  switch (ext) {
    case 'go':
      return (await import('@codemirror/lang-go')).go()
    case 'js':
    case 'mjs':
    case 'cjs':
    case 'jsx':
      return (await import('@codemirror/lang-javascript')).javascript({ jsx: ext === 'jsx' })
    case 'ts':
    case 'mts':
    case 'cts':
    case 'tsx':
      return (await import('@codemirror/lang-javascript')).javascript({ typescript: true, jsx: ext === 'tsx' })
    case 'json':
      return (await import('@codemirror/lang-json')).json()
    case 'html':
    case 'htm':
    case 'tmpl':
    case 'gohtml':
      return (await import('@codemirror/lang-html')).html()
    case 'css':
      return (await import('@codemirror/lang-css')).css()
    case 'yaml':
    case 'yml':
      return (await import('@codemirror/lang-yaml')).yaml()
    case 'md':
    case 'markdown':
      return (await import('@codemirror/lang-markdown')).markdown()
    case 'toml':
      return StreamLanguage.define((await import('@codemirror/legacy-modes/mode/toml')).toml)
    case 'sh':
    case 'bash':
    case 'zsh':
      return StreamLanguage.define((await import('@codemirror/legacy-modes/mode/shell')).shell)
    case 'nginx':
      return StreamLanguage.define((await import('@codemirror/legacy-modes/mode/nginx')).nginx)
    case 'cnf':
    case 'ini':
      return StreamLanguage.define((await import('@codemirror/legacy-modes/mode/properties')).properties)
    default:
      return null
  }
}

function reportDirty(doc: Text): void {
  const dirty = saved !== null && !doc.eq(saved)
  if (dirty !== wasDirty) {
    wasDirty = dirty
    emit('dirty', dirty)
  }
}

onMounted(() => {
  const el = host.value
  if (!el) return
  const root = el.attachShadow({ mode: 'open' })
  const mount = document.createElement('div')
  mount.style.height = '100%'
  root.appendChild(mount)

  // gofmt indents with tabs; everything else gets two spaces
  const tabs = /\.go$|(^|\/)makefile$/i.test(props.filename)
  view = new EditorView({
    root,
    parent: mount,
    state: EditorState.create({
      doc: props.doc,
      extensions: [
        lineNumbers(),
        highlightActiveLine(),
        highlightActiveLineGutter(),
        history(),
        drawSelection(),
        indentOnInput(),
        bracketMatching(),
        highlightSelectionMatches(),
        search({ top: true }),
        EditorState.tabSize.of(4),
        indentUnit.of(tabs ? '\t' : '  '),
        keymap.of([...defaultKeymap, ...historyKeymap, ...searchKeymap, indentWithTab]),
        syntaxHighlighting(highlight),
        language.of([]),
        theme,
        EditorView.contentAttributes.of({ 'aria-label': `Nội dung tệp ${props.filename}`, spellcheck: 'false' }),
        EditorView.updateListener.of((u) => {
          if (u.docChanged) reportDirty(u.state.doc)
        }),
      ],
    }),
  })
  saved = view.state.doc
  if (props.autofocus) view.focus()

  void languageFor(props.filename)
    .then((ext) => {
      if (ext && view) view.dispatch({ effects: language.reconfigure(ext) })
    })
    .catch(() => {
      // highlighting is a nicety: without its chunk the file is still editable
    })
})

onBeforeUnmount(() => {
  view?.destroy()
  view = null
})

defineExpose({
  /** the text as it is now */
  getValue: (): string => view?.state.doc.toString() ?? props.doc,
  /** the current text is what is on disk */
  markSaved(): void {
    if (!view) return
    saved = view.state.doc
    reportDirty(saved)
  },
  /** replaces the whole text (reload from disk) */
  setValue(text: string): void {
    if (!view) return
    view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } })
    saved = view.state.doc
    reportDirty(saved)
  },
  focus: (): void => view?.focus(),
})
</script>

<template>
  <div ref="host" class="code-host" />
</template>

<style scoped>
.code-host {
  flex: 1;
  min-height: 0;
  height: 100%;
  overflow: hidden;
}
</style>
