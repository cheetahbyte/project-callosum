import initWasm, * as wasm from '@orbiq-one/bot-mascot'
import { fluffy, mountAvatar, type AvatarDefinition, type AvatarOptions } from '@orbiq-one/bot-mascot/mount'

await initWasm()

export const mount = (element: HTMLElement, definition: AvatarDefinition, options: Omit<AvatarOptions, 'definition'>) =>
  mountAvatar(wasm, element, { definition, material: fluffy, label: '', ...options })
