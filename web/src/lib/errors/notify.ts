import { toast } from 'sonner'
import { UnknownResultError } from '@/lib/unconfirmed'
import { parseApiError } from './parseApiError'

export function notifyError(err: unknown): void {
  if (err instanceof UnknownResultError) return // UnconfirmedDialog tells more
  const { title, message } = parseApiError(err)
  toast.error(title, { description: message })
}

export function notifyInfo(message: string): void {
  toast.info(message)
}

export function notifySuccess(message: string): void {
  toast.success(message)
}
