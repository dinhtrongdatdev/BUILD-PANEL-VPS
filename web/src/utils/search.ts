/** "Tiếng Việt" is found by "tieng viet". */
export const plain = (s: string): string =>
  s
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .replace(/đ/gi, 'd')
    .toLowerCase()

/** Every word of the query is somewhere in the text. */
export function found(text: string, query: string): boolean {
  const t = plain(text)
  return plain(query)
    .split(/\s+/)
    .every((w) => t.includes(w))
}
