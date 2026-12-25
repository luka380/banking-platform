import { isAxiosError, type AxiosRequestConfig } from 'axios'
import { decodeAuthToken } from '@/lib/utils/jwt'

/**
 * Remembers what was sent to the bank and not answered yet. When the answer is lost or is an
 * error of the server, the bank may have done it all the same, and doing it again could pay
 * or buy twice. It is kept in localStorage, so that a reloaded or closed page does not forget it.
 */
export type ActionKind =
  | 'payment'
  | 'transfer'
  | 'order'
  | 'recurringOrder'
  | 'fundInvestment'
  | 'fundPayout'
  | 'loanRequest'
  | 'cardRequest'
  | 'virtualCard'
  | 'card'
  | 'account'

export interface UnconfirmedAction {
  key: string
  kind: ActionKind
  user: string
  /** The browser tab that sent it. */
  tab: string
  at: number
  /** The answer is lost. Without it the answer may still come. */
  unknown?: boolean
  /** Its result can be asked for with the same approval. */
  transaction?: { id: number; challengeId: number }
}

export class UnknownResultError extends Error {
  constructor() {
    super('The answer of the bank was lost. It may have been done, so do not repeat it yet.')
  }
}

/** True when the bank may have done what was asked. Only a 4xx is a refusal. */
export function isUnknownResult(error: unknown): boolean {
  if (error instanceof UnknownResultError) return true
  return isAxiosError(error) && (!error.response || error.response.status >= 500)
}

const STORAGE_KEY = 'unconfirmed_actions'
const TAB_KEY = 'tab_id'
/** Another tab may still be waiting for the answer. */
const OTHER_TAB_MS = 60_000
/** An answer that takes longer is worth a word, once the user has left the page. */
const SLOW_MS = 10_000

const newId = () => `${Date.now()}-${Math.random().toString(36).slice(2)}`
/** What this page still waits for, and whether the user has left the place that sent it. */
const waiting = new Map<string, boolean>()
const listeners = new Set<() => void>()

function currentUser(): string {
  const token = sessionStorage.getItem('access_token')
  const user = token ? decodeAuthToken(token) : null
  return user ? `${user.system_type}-${user.id}` : ''
}

function currentTab(): string {
  const tab = sessionStorage.getItem(TAB_KEY) ?? newId()
  sessionStorage.setItem(TAB_KEY, tab)
  return tab
}

export function snapshot(): string {
  return localStorage.getItem(STORAGE_KEY) ?? '[]'
}

function read(): UnconfirmedAction[] {
  try {
    return JSON.parse(snapshot()) as UnconfirmedAction[]
  } catch {
    return []
  }
}

function change(update: (actions: UnconfirmedAction[]) => UnconfirmedAction[]) {
  localStorage.setItem(STORAGE_KEY, JSON.stringify(update(read())))
  listeners.forEach((listener) => listener())
}

export function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  window.addEventListener('storage', listener)
  return () => {
    listeners.delete(listener)
    window.removeEventListener('storage', listener)
  }
}

export function forget(key: string) {
  waiting.delete(key)
  change((actions) => actions.filter((action) => action.key !== key))
}

/** Whoever leaves the page that waits for an answer could send the same again elsewhere. */
export function leavePage() {
  waiting.forEach((_, key) => waiting.set(key, true))
}

function isUnconfirmed(action: UnconfirmedAction, tab: string): boolean {
  const age = Date.now() - action.at
  const left = waiting.get(action.key)
  if (left !== undefined) return left && (!!action.transaction || age > SLOW_MS)
  return !!action.unknown || action.tab === tab || age > OTHER_TAB_MS
}

/** What the current user has sent and nobody knows the result of. */
export function unconfirmedActions(): UnconfirmedAction[] {
  const user = currentUser()
  const tab = currentTab()
  return read().filter((action) => action.user === user && isUnconfirmed(action, tab))
}

/**
 * Sends something that must not be repeated blindly, and remembers it until the bank answers.
 * A browser repeats a request by itself when the connection breaks. The key in the config
 * tells the bank that it is the same one.
 */
export async function tracked<T>(
  kind: ActionKind,
  send: (config: AxiosRequestConfig) => Promise<T>,
  transaction?: UnconfirmedAction['transaction']
): Promise<T> {
  const key = newId()
  waiting.set(key, false)
  change((actions) => [
    ...actions.filter(
      (a) => !transaction || a.kind !== kind || a.transaction?.id !== transaction.id
    ),
    { key, kind, user: currentUser(), tab: currentTab(), at: Date.now(), transaction },
  ])
  try {
    const result = await send({ headers: { 'Idempotency-Key': key } })
    forget(key)
    return result
  } catch (error) {
    if (!isUnknownResult(error)) {
      forget(key)
      throw error
    }
    waiting.delete(key)
    change((actions) => actions.map((a) => (a.key === key ? { ...a, unknown: true } : a)))
    throw new UnknownResultError()
  }
}
