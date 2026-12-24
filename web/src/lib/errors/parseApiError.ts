import { AxiosError } from 'axios'

export interface AppError {
  title: string
  message: string
  code?: string
  status?: number
}

const TITLE_BY_STATUS: Record<number, string> = {
  400: 'Invalid request',
  401: 'Not authenticated',
  403: 'Not allowed',
  404: 'Not found',
  409: 'Conflict',
  422: 'Validation failed',
}

function titleByStatus(s: number): string {
  if (TITLE_BY_STATUS[s]) return TITLE_BY_STATUS[s]
  if (s >= 500) return 'Server error'
  return 'Request failed'
}

function defaultByStatus(s: number): string {
  if (s >= 500) return 'The server reported an error. Please try again in a moment.'
  if (s === 401) return 'Your session expired. Please log in again.'
  if (s === 403) return 'You do not have permission to do that.'
  if (s === 404) return 'We could not find what you were looking for.'
  return 'The bank could not accept this request. Check what you entered and try again.'
}

// Names of fields and functions, and the messages of libraries and of the database.
const TECHNICAL =
  /[a-z0-9]_[a-z]|\w\(|rpc error|desc = |SQLSTATE|\bjson\b|unmarshal|Field validation|constraint|\bnil\b|dial tcp|panic|connection refused/i

/** A sentence a user can read, made from a text of the server, or null when it has none. */
export function toPlainMessage(text: string): string | null {
  // Services put details in front: "SetActuaryLimit(employee=2): invalid actuary limit".
  const lastPart = text.split(/(?:: | desc = )/).at(-1) ?? ''
  const plain = [text, lastPart].map((t) => t.trim()).find((t) => t && !TECHNICAL.test(t))
  return plain ? plain[0].toUpperCase() + plain.slice(1) : null
}

function isAxiosError(err: unknown): err is AxiosError {
  return Boolean(err) && typeof err === 'object' && 'isAxiosError' in (err as object)
}

export function parseApiError(err: unknown): AppError {
  if (isAxiosError(err)) {
    if (err.code === 'ECONNABORTED') {
      return {
        title: 'Request timed out',
        message: 'The server took too long to respond. Please try again.',
      }
    }
    if (err.response) {
      const status = err.response.status
      const data = err.response.data as { error?: unknown; code?: unknown } | undefined
      const rawError = data?.error

      const nested = (rawError ?? {}) as { message?: unknown; code?: unknown }
      const text = typeof rawError === 'string' ? rawError : nested.message
      const code = [data?.code, nested.code].find((c) => typeof c === 'string')
      const message =
        (status < 500 && typeof text === 'string' && toPlainMessage(text)) ||
        defaultByStatus(status)

      return {
        title: titleByStatus(status),
        message,
        ...(typeof code === 'string' ? { code } : {}),
        status,
      }
    }
    return {
      title: 'Network error',
      message: 'Could not reach the server. Check your connection.',
    }
  }
  // A plain Error carries a message of the app; TypeError and the like are bugs.
  const text = err instanceof Error && err.name === 'Error' ? err.message : err
  return {
    title: 'Something went wrong',
    message: (typeof text === 'string' && toPlainMessage(text)) || 'Unexpected error occurred.',
  }
}
