// Runtime-configurable backend host. The app talks to the server it was built
// for (VITE_API_HOST, see vite.config.ts); the login screen and the sidebar let
// the user enter another address instead. The choice is kept in localStorage and
// read by axios on every request, so a switch takes effect without a rebuild.

declare const __API_HOST__: string | undefined

export const STORAGE_KEY_PRESET = 'exbanka.backendPreset'
export const STORAGE_KEY_CUSTOM_URL = 'exbanka.backendCustomUrl'

export type BackendPresetId = 'default' | 'custom'

export interface BackendPreset {
  id: BackendPresetId
  label: string
}

export const DEFAULT_HOST = stripTrailingSlash(
  typeof __API_HOST__ !== 'undefined' && __API_HOST__ ? __API_HOST__ : 'http://localhost:8080'
)

export const DEFAULT_PRESET_ID: BackendPresetId = 'default'
export const CUSTOM_PRESET_ID: BackendPresetId = 'custom'

export const BACKEND_PRESETS: ReadonlyArray<BackendPreset> = [
  { id: DEFAULT_PRESET_ID, label: `This bank — ${DEFAULT_HOST}` },
  { id: CUSTOM_PRESET_ID, label: 'Another server (enter its address)' },
]

function readStoredPresetId(): BackendPresetId {
  return localStorage.getItem(STORAGE_KEY_PRESET) === CUSTOM_PRESET_ID
    ? CUSTOM_PRESET_ID
    : DEFAULT_PRESET_ID
}

function readStoredCustomUrl(): string {
  return localStorage.getItem(STORAGE_KEY_CUSTOM_URL) ?? ''
}

function stripTrailingSlash(url: string): string {
  return url.replace(/\/+$/, '')
}

function isValidUrl(value: string): boolean {
  if (!value) return false
  try {
    const u = new URL(value)
    return u.protocol === 'http:' || u.protocol === 'https:'
  } catch {
    return false
  }
}

export interface BackendSelection {
  presetId: BackendPresetId
  customUrl: string
  host: string
}

export function getCurrentSelection(): BackendSelection {
  const presetId = readStoredPresetId()
  const customUrl = readStoredCustomUrl()
  return { presetId, customUrl, host: stripTrailingSlash(resolveHost(presetId, customUrl)) }
}

export function getCurrentHost(): string {
  return getCurrentSelection().host
}

function resolveHost(presetId: BackendPresetId, customUrl: string): string {
  return presetId === CUSTOM_PRESET_ID && isValidUrl(customUrl) ? customUrl : DEFAULT_HOST
}

export interface SetSelectionInput {
  presetId: BackendPresetId
  customUrl?: string
}

export function setSelection({ presetId, customUrl }: SetSelectionInput): void {
  if (presetId === CUSTOM_PRESET_ID) {
    if (!customUrl || !isValidUrl(customUrl)) {
      throw new Error('Enter a full address that starts with http:// or https://.')
    }
    localStorage.setItem(STORAGE_KEY_CUSTOM_URL, stripTrailingSlash(customUrl))
  }
  localStorage.setItem(STORAGE_KEY_PRESET, presetId)
  emit(getCurrentHost())
}

type Listener = (host: string) => void
const listeners = new Set<Listener>()

export function subscribeToHostChange(listener: Listener): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

function emit(host: string): void {
  for (const listener of listeners) {
    listener(host)
  }
}
