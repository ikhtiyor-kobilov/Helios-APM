import { skyPhase } from './sky'

/*
 * Which theme the reader gets, and when. Pure, so it is a unit test rather
 * than a screenshot.
 */

export type ThemeChoice = 'auto' | 'day' | 'night'
export type Theme = 'day' | 'night'

export const THEME_CHOICES: readonly ThemeChoice[] = ['auto', 'day', 'night']

export function isThemeChoice(value: unknown): value is ThemeChoice {
  return typeof value === 'string' && (THEME_CHOICES as readonly string[]).includes(value)
}

/**
 * The theme for a choice at a moment.
 *
 * Only the day phase is light. Dawn and dusk are dark on purpose: at six in
 * the morning the room is still dark, and a white console at that hour is the
 * glare the night theme exists to spare.
 */
export function themeFor(choice: ThemeChoice, at: Date): Theme {
  if (choice !== 'auto') return choice
  return skyPhase(at) === 'day' ? 'day' : 'night'
}
