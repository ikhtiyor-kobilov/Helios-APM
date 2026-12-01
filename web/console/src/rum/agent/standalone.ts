import { type RumAgent, type RumConfig, startAgent } from './agent'
import { VERSION } from './version'

/*
 * The script-tag build (dist/rum/helios-rum.js, served at /rum/helios-rum.js).
 *
 *   <script defer src="https://apm.example.com/rum/helios-rum.js"
 *           data-key="hrum_..." data-environment="production" data-version="1.4.2"></script>
 *
 * starts itself from its data- attributes, reporting to the origin it was
 * loaded from. HeliosRum.init(config) starts it by hand instead; setUser,
 * setAttribute and addError work either way.
 */

export interface HeliosRumGlobal {
  version: string
  init(config: RumConfig): void
  setUser(id: string | undefined): void
  setAttribute(key: string, value: string | number | boolean | undefined): void
  addError(error: unknown): void
  flush(): void
}

declare global {
  interface Window {
    HeliosRum?: HeliosRumGlobal
  }
}

let agent: RumAgent | undefined

const api: HeliosRumGlobal = {
  version: VERSION,
  init(config) {
    agent ??= startAgent(config)
  },
  setUser: (id) => agent?.setUser(id),
  setAttribute: (key, value) => agent?.setAttribute(key, value),
  addError: (error) => agent?.addError(error),
  flush: () => agent?.flush(),
}

function list(raw: string | undefined): string[] | undefined {
  const items = raw?.split(',').map((s) => s.trim()).filter(Boolean)
  return items && items.length > 0 ? items : undefined
}

try {
  if (!window.HeliosRum) {
    window.HeliosRum = api
    const script = document.currentScript as HTMLScriptElement | null
    const data = script?.dataset
    if (script && data?.key) {
      const rate = data.sampleRate ? Number(data.sampleRate) : undefined
      api.init({
        endpoint: data.endpoint || new URL(script.src).origin,
        key: data.key,
        version: data.version,
        environment: data.environment,
        sampleRate: rate !== undefined && Number.isFinite(rate) ? rate : undefined,
        propagateTo: list(data.propagateTo),
      })
    }
  }
} catch {
  // A page whose script tag was mangled keeps working without RUM.
}
