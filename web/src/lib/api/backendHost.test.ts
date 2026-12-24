import {
  BACKEND_PRESETS,
  DEFAULT_PRESET_ID,
  CUSTOM_PRESET_ID,
  DEFAULT_HOST,
  getCurrentHost,
  getCurrentSelection,
  setSelection,
  subscribeToHostChange,
  STORAGE_KEY_PRESET,
  STORAGE_KEY_CUSTOM_URL,
} from '@/lib/api/backendHost'

describe('BACKEND_PRESETS', () => {
  it('offers only the own server and an address the user enters', () => {
    expect(BACKEND_PRESETS.map((p) => p.id)).toEqual([DEFAULT_PRESET_ID, CUSTOM_PRESET_ID])
    expect(DEFAULT_HOST).toBe('http://localhost:8080')
    expect(BACKEND_PRESETS[0].label).toContain(DEFAULT_HOST)
  })
})

describe('getCurrentHost / getCurrentSelection', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('falls back to the default preset when nothing is stored', () => {
    const selection = getCurrentSelection()
    expect(selection.presetId).toBe(DEFAULT_PRESET_ID)
    expect(getCurrentHost()).toBe(DEFAULT_HOST)
  })

  it('falls back to the own server when an unknown server is stored', () => {
    localStorage.setItem(STORAGE_KEY_PRESET, 'instance2')
    expect(getCurrentHost()).toBe(DEFAULT_HOST)
  })

  it('returns the stored custom URL when custom is selected', () => {
    localStorage.setItem(STORAGE_KEY_PRESET, 'custom')
    localStorage.setItem(STORAGE_KEY_CUSTOM_URL, 'https://my.custom.api')
    expect(getCurrentHost()).toBe('https://my.custom.api')
  })

  it('falls back to default when custom is selected but no URL was saved', () => {
    localStorage.setItem(STORAGE_KEY_PRESET, 'custom')
    expect(getCurrentHost()).toBe(DEFAULT_HOST)
  })

  it('strips trailing slashes from the resolved host', () => {
    localStorage.setItem(STORAGE_KEY_PRESET, 'custom')
    localStorage.setItem(STORAGE_KEY_CUSTOM_URL, 'https://my.api/')
    expect(getCurrentHost()).toBe('https://my.api')
  })
})

describe('setSelection', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('persists a preset selection', () => {
    setSelection({ presetId: 'custom', customUrl: 'https://staging.example.com' })
    setSelection({ presetId: 'default' })
    expect(localStorage.getItem(STORAGE_KEY_PRESET)).toBe('default')
    expect(getCurrentHost()).toBe(DEFAULT_HOST)
  })

  it('persists a custom selection with URL', () => {
    setSelection({ presetId: 'custom', customUrl: 'https://staging.example.com' })
    expect(localStorage.getItem(STORAGE_KEY_PRESET)).toBe('custom')
    expect(localStorage.getItem(STORAGE_KEY_CUSTOM_URL)).toBe('https://staging.example.com')
    expect(getCurrentHost()).toBe('https://staging.example.com')
  })

  it('rejects an empty custom URL', () => {
    expect(() => setSelection({ presetId: 'custom', customUrl: '' })).toThrow(/address/i)
  })

  it('rejects a non-http(s) custom URL', () => {
    expect(() => setSelection({ presetId: 'custom', customUrl: 'ftp://x' })).toThrow(/address/i)
  })
})

describe('subscribeToHostChange', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('notifies subscribers when the host changes', () => {
    const listener = jest.fn()
    const unsubscribe = subscribeToHostChange(listener)
    setSelection({ presetId: 'custom', customUrl: 'https://staging.example.com' })
    expect(listener).toHaveBeenCalledWith('https://staging.example.com')
    unsubscribe()
  })

  it('does not call listener after unsubscribe', () => {
    const listener = jest.fn()
    const unsubscribe = subscribeToHostChange(listener)
    unsubscribe()
    setSelection({ presetId: 'default' })
    expect(listener).not.toHaveBeenCalled()
  })
})
