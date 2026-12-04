import type { Dictionary } from './dictionary'
import { en } from './en'
import type { Lang } from './langs'
import { ru } from './ru'
import { uk } from './uk'

export const DICTIONARIES: Record<Lang, Dictionary> = { ua: uk, ru, en }
