import apiMd from '../../../../docs/api.md?raw'
import openapiJson from '../../../../docs/openapi.json?raw'

// The remote API's documentation is one Markdown file, docs/api.md: shown
// here, served to programs at /papi/v1/docs and read on GitHub. This reads
// the few Markdown forms that file uses; anything else shows as plain text.

export interface CodeBlock {
  lang: string
  text: string
}

export type Block =
  | { kind: 'heading' | 'text'; text: string }
  | { kind: 'list'; ordered: boolean; items: string[] }
  | { kind: 'table'; head: string[]; rows: string[][] }
  /** Code blocks that follow each other are the same example in several languages. */
  | { kind: 'code'; codes: CodeBlock[] }

export interface Section {
  title: string
  blocks: Block[]
}

const HOST = 'PANEL_HOST'
const SITE = 'ten-website'

function fill(text: string, host: string, site: string): string {
  return text.replaceAll(HOST, host).replaceAll(SITE, site || SITE)
}

export const apiMarkdown = (host: string, site: string): string => fill(apiMd.replaceAll('\r\n', '\n'), host, site)
export const apiOpenapi = (host: string): string => fill(openapiJson, host, '')

/** What is pasted into an AI tool: the task, then the whole documentation. */
export function aiPrompt(host: string, site: string): string {
  return [
    'Hãy giúp tôi nối ứng dụng của tôi với API của VPanel theo đúng tài liệu bên dưới.',
    'Trước khi viết mã, hãy xem ứng dụng đang dùng ngôn ngữ và framework nào, và làm theo mục "Dành cho công cụ AI".',
    'Token nằm trong biến môi trường VPANEL_API_KEY; tôi sẽ tự đặt, đừng hỏi giá trị của nó.',
    '',
    '---',
    '',
    apiMarkdown(host, site),
  ].join('\n')
}

const cells = (line: string): string[] =>
  line
    .replace(/^\||\|$/g, '')
    .split('|')
    .map((c) => c.trim())

/** Splits the text into its "##" sections; what stands before the first one opens it. */
export function parseDocs(md: string): Section[] {
  const lines = md.split('\n')
  const intro: Block[] = []
  const sections: Section[] = []
  let blocks = intro
  for (let i = 0; i < lines.length; ) {
    const line = lines[i]!
    const last = blocks[blocks.length - 1]
    if (line.startsWith('```')) {
      const body: string[] = []
      for (i++; i < lines.length && !lines[i]!.startsWith('```'); i++) body.push(lines[i]!)
      i++
      const code = { lang: line.slice(3).trim(), text: body.join('\n') }
      if (last?.kind === 'code') last.codes.push(code)
      else blocks.push({ kind: 'code', codes: [code] })
      continue
    }
    if (line.startsWith('## ')) {
      blocks = sections.length ? [] : intro
      sections.push({ title: line.slice(3), blocks })
    } else if (line.startsWith('### ')) {
      blocks.push({ kind: 'heading', text: line.slice(4) })
    } else if (line.startsWith('|')) {
      const rows: string[][] = []
      for (; i < lines.length && lines[i]!.startsWith('|'); i++) rows.push(cells(lines[i]!))
      blocks.push({ kind: 'table', head: rows[0]!, rows: rows.slice(2) })
      continue
    } else if (/^(- |\d+\. )/.test(line)) {
      const items: string[] = []
      const ordered = !line.startsWith('- ')
      for (; i < lines.length && /^(- |\d+\. )/.test(lines[i]!); i++) items.push(lines[i]!.replace(/^(- |\d+\. )/, ''))
      blocks.push({ kind: 'list', ordered, items })
      continue
    } else if (line.trim() && !line.startsWith('# ')) {
      blocks.push({ kind: 'text', text: line })
    }
    i++
  }
  return sections
}

export interface Span {
  kind: 'text' | 'code' | 'strong'
  text: string
}

/** `code` and **strong** inside a line. */
export function spans(text: string): Span[] {
  return text
    .split(/(`[^`]+`|\*\*[^*]+\*\*)/)
    .filter(Boolean)
    .map((s) =>
      s.length > 2 && s.startsWith('`')
        ? { kind: 'code', text: s.slice(1, -1) }
        : s.length > 4 && s.startsWith('**')
          ? { kind: 'strong', text: s.slice(2, -2) }
          : { kind: 'text', text: s },
    )
}

const LANGS: Record<string, string> = { bash: 'cURL', js: 'Node.js', php: 'PHP', python: 'Python', json: 'JSON' }
export const langName = (lang: string): string => LANGS[lang] ?? lang
