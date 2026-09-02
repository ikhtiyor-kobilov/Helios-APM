import './styles/landing.css'

import { mountHero } from './hero/hero'
import { revealOnScroll } from './reveal'

/*
 * The page is complete HTML before this file runs. Everything here is
 * enhancement: the hero's animated field, the reveals, and the year in the
 * footer. A reader with a blocked bundle still gets the whole argument.
 */

const canvas = document.querySelector<HTMLCanvasElement>('#hero-canvas')
if (canvas) mountHero(canvas, document.querySelector<HTMLElement>('#hero-labels'))

revealOnScroll()

for (const slot of document.querySelectorAll<HTMLElement>('[data-year]')) {
  slot.textContent = String(new Date().getFullYear())
}
