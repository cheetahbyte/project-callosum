import type { AvatarDefinition } from '@orbiq-one/bot-mascot/mount'
import type { Assistants } from '@/live/api'

const paths = new Map([
  ['chat', 'M30 14H70Q92 14 92 36V58Q92 80 70 80H48L24 92V79Q8 76 8 58V36Q8 14 30 14Z'],
  ['controller', 'M30 24H70Q86 24 90 55L94 72Q92 94 68 70H32Q8 94 6 72L10 55Q14 24 30 24Z'],
  ['barbell', 'M5 33H15V20H27V31H73V20H85V33H95V67H85V80H73V69H27V80H15V67H5Z'],
  ['lightbulb', 'M38 90V77C-3 46 20 9 50 9C80 9 103 46 62 77V90Z'],
  ['mug', 'M14 22H76V30C103 30 103 70 76 70Q74 86 58 86H32Q14 86 14 68Z'],
  ['sprout', 'M50 32Q53 6 86 9Q85 31 60 33C104 46 82 90 50 90C18 90 -4 46 40 33Q15 31 14 9Q47 6 50 32Z'],
  ['watering-can', 'M20 30H78V46L97 28L78 72V84H20V68C-4 68 -4 30 20 30Z'],
])

export function runtimeFace({ id, name, avatar }: typeof Assistants.infer.assistants[number]): AvatarDefinition {
  const { body, eyes, palette, features, mouth, version, shape } = avatar
  if (body && eyes) return { id: avatar.id || id, name: avatar.name || name, version: version === 2 || palette || features || mouth ? 2 : 1, body, eyes, palette, features, mouth }
  return {
    version: 1, id, name, body: { path: paths.get(shape ?? '') ?? paths.get('chat')! },
    eyes: { x: shape === 'mug' ? 45 : 50, y: shape === 'sprout' ? 56 : 48, spacing: 22, scale: 1 },
  }
}
