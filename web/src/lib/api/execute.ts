import { isAxiosError } from 'axios'
import { apiClient } from '@/lib/api/axios'
import { isUnknownResult, tracked, UnknownResultError } from '@/lib/unconfirmed'

interface Executed {
  status?: string
  failure_reason?: string
}

export type TransactionKind = 'payment' | 'transfer'

const RESULT_POLL_MS = 1000
const RESULT_POLLS = 20
const REPEAT_MS = 2000
const REPEATS = 10
/** The bank gives up after 45 seconds. */
const ANSWER_LIMIT_MS = 60_000
const READ_LIMIT_MS = 10_000

const pause = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

const isNotFound = (error: unknown) => isAxiosError(error) && error.response?.status === 404

/** The state of the transaction, or null when nobody can tell it now. */
const read = <T>(path: string): Promise<T | null> =>
  apiClient
    .get<T>(path, { timeout: READ_LIMIT_MS })
    .then((response) => response.data)
    .catch(() => null)

/**
 * Executes an approved payment or transfer and finds out what has become of it. The request
 * can be repeated: the money moves once. An error alone says nothing about the money, so the
 * transaction itself is asked. Another bank may need a while to answer: after 20 seconds the
 * transaction is returned with the status 'processing'.
 *
 * Throws the reason when no money has moved, and UnknownResultError when nobody could tell.
 */
export async function settle<T extends Executed>(
  kind: TransactionKind,
  id: number,
  challengeId: number
): Promise<T> {
  const path = `/me/${kind}s/${id}`
  for (let attempt = 0; attempt < REPEATS; attempt++) {
    if (attempt > 0) await pause(REPEAT_MS)
    let result: T | null
    let refusal: unknown = null
    try {
      const { data } = await apiClient.post<T>(
        `${path}/execute`,
        { challenge_id: challengeId },
        { timeout: ANSWER_LIMIT_MS }
      )
      result = data
    } catch (error) {
      if (!isUnknownResult(error)) refusal = error
      result = await read<T>(path)
    }
    for (let i = 0; i < RESULT_POLLS && result?.status === 'processing'; i++) {
      await pause(RESULT_POLL_MS)
      result = (await read<T>(path)) ?? result
    }
    if (result?.status === 'failed' || result?.status === 'cancelled') {
      throw new Error(result.failure_reason || `The bank did not make the ${kind}.`)
    }
    if (result && result.status !== 'pending_verification') return result
    // It has not begun and the bank does not want to begin it, or there is no such transaction.
    if (refusal && (result || isNotFound(refusal))) throw refusal
  }
  throw new UnknownResultError()
}

export function execute<T extends Executed>(
  kind: TransactionKind,
  id: number,
  challengeId: number
): Promise<T> {
  return tracked(kind, () => settle<T>(kind, id, challengeId), { id, challengeId })
}
