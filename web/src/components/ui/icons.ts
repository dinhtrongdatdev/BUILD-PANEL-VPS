// Icon set: one SVG path per icon on a 24x24 grid, drawn as 1.75px strokes by
// AppIcon.vue. Add an icon by adding a key here.

const CIRCLE = 'M3 12a9 9 0 1 0 18 0a9 9 0 1 0-18 0'

export const icons = {
  dashboard: 'M4 4h7v7H4z M13 4h7v4h-7z M13 11h7v9h-7z M4 14h7v6H4z',
  shield: 'M12 3l7 3v5c0 4.6-3 8.3-7 10c-4-1.7-7-5.4-7-10V6z M9 12l2 2l4-4',
  logs: 'M6 3h9l4 4v14H6z M15 3v4h4 M9 12h7 M9 16h7',
  settings: 'M4 7h9 M17 7h3 M13 7a2 2 0 1 0 4 0a2 2 0 1 0-4 0 M4 17h3 M11 17h9 M7 17a2 2 0 1 0 4 0a2 2 0 1 0-4 0',
  menu: 'M4 7h16 M4 12h16 M4 17h16',
  close: 'M6 6l12 12 M18 6L6 18',
  sun: 'M8 12a4 4 0 1 0 8 0a4 4 0 1 0-8 0 M12 2v2 M12 20v2 M2 12h2 M20 12h2 M4.9 4.9l1.4 1.4 M17.7 17.7l1.4 1.4 M4.9 19.1l1.4-1.4 M17.7 6.3l1.4-1.4',
  moon: 'M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z',
  user: 'M8 8a4 4 0 1 0 8 0a4 4 0 1 0-8 0 M4 21a8 8 0 0 1 16 0',
  logout: 'M10 4H5v16h5 M14 8l4 4l-4 4 M18 12H9',
  'chevron-down': 'M6 9l6 6l6-6',
  check: 'M5 12.5l4.5 4.5L19 7.5',
  'check-circle': `${CIRCLE} M8.5 12.5l2.5 2.5l4.5-5`,
  'x-circle': `${CIRCLE} M9 9l6 6 M15 9l-6 6`,
  alert: 'M12 4l9 16H3z M12 10v4 M12 17v.5',
  info: `${CIRCLE} M12 11v5 M12 8v.5`,
  ban: `${CIRCLE} M5.6 5.6l12.8 12.8`,
  copy: 'M9 9h11v11H9z M5 15H4V4h11v1',
  download: 'M12 4v11 M7 11l5 5l5-5 M5 20h14',
  search: 'M5 11a6 6 0 1 0 12 0a6 6 0 1 0-12 0 M15.5 15.5L20 20',
  refresh: 'M20 12a8 8 0 1 1-2.3-5.6 M20 4v4h-4',
  server: 'M4 5h16v6H4z M4 13h16v6H4z M8 8h.01 M8 16h.01',
  cpu: 'M7 7h10v10H7z M10 10h4v4h-4z M10 3v4 M14 3v4 M10 17v4 M14 17v4 M3 10h4 M3 14h4 M17 10h4 M17 14h4',
  memory: 'M3 8h18v8H3z M7 16v3 M12 16v3 M17 16v3 M8 11v2 M12 11v2 M16 11v2',
  swap: 'M4 8h14 M15 5l3 3l-3 3 M20 16H6 M9 13l-3 3l3 3',
  activity: 'M3 12h4l3-8l4 16l3-8h4',
  disk: 'M4 14h16v5H4z M4 14l3-9h10l3 9 M8 16.5h.01',
  'arrow-down': 'M12 5v14 M6 13l6 6l6-6',
  'arrow-up': 'M12 19V5 M6 11l6-6l6 6',
  clock: `${CIRCLE} M12 7v5l3 2`,
  key: 'M4 15a4 4 0 1 0 8 0a4 4 0 1 0-8 0 M11 12l8-8 M16 7l3 3 M13.5 9.5l2 2',
  lock: 'M6 11h12v9H6z M8.5 11V8a3.5 3.5 0 0 1 7 0v3',
  devices: 'M3 5h13v9H3z M7 18h5 M9.5 14v4 M18 9h3v10h-3z',
  box: 'M12 3l8 4.5v9L12 21l-8-4.5v-9z M4 7.5l8 4.5l8-4.5 M12 12v9',
  play: 'M8 5l11 7l-11 7z',
  stop: 'M6.5 6.5h11v11h-11z',
  plus: 'M12 5v14 M5 12h14',
  upload: 'M12 16V5 M7 9l5-5l5 5 M5 20h14',
  trash: 'M4 7h16 M9 7V4h6v3 M6.5 7l1 13h9l1-13 M10 11v5 M14 11v5',
  'arrow-left': 'M19 12H5 M11 6l-6 6l6 6',
} as const

export type IconName = keyof typeof icons
