import initWasm, * as wasm from '@orbiq-one/bot-mascot'
import { fluffy, glass, metal, mountAvatar, type AvatarDefinition, type AvatarOptions } from '@orbiq-one/bot-mascot/mount'

await initWasm()

export const material = (name?: string) => name === 'glass' ? glass : name === 'metal' ? metal : name === 'fluffy' ? fluffy : 'flat' as const

export const mount = (element: HTMLElement, definition: AvatarDefinition, options: Omit<AvatarOptions, 'definition'>) =>
  mountAvatar(wasm, element, { definition, material: fluffy, label: '', ...options })
