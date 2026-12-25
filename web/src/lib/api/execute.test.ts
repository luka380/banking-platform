import { AxiosError } from 'axios'
import { apiClient } from '@/lib/api/axios'
import { executePayment } from '@/lib/api/payments'
import { executeTransfer } from '@/lib/api/transfers'
import { unconfirmedActions, UnknownResultError } from '@/lib/unconfirmed'

jest.mock('@/lib/api/axios', () => ({ apiClient: { get: jest.fn(), post: jest.fn() } }))

const post = jest.mocked(apiClient.post)
const get = jest.mocked(apiClient.get)

const lost = new AxiosError('Network Error', 'ERR_NETWORK')
const answer = (status: number, message = 'x') =>
  new AxiosError(`${status}`, undefined, undefined, null, {
    status,
    data: { error: { message } },
  } as never)
const state = (status: string, more = {}) => ({ data: { id: 5, status, ...more } })

beforeEach(() => {
  jest.useFakeTimers()
  localStorage.clear()
  sessionStorage.clear()
  post.mockReset()
  get.mockReset()
})
afterEach(() => jest.useRealTimers())

describe.each([
  { kind: 'payment', execute: executePayment },
  { kind: 'transfer', execute: executeTransfer },
])('a $kind whose answer is not clear', ({ kind, execute }) => {
  const run = async (ms = 0) => {
    let outcome: unknown = 'no answer yet'
    execute(5, 9).then(
      (value) => (outcome = value),
      (error) => (outcome = error)
    )
    await jest.advanceTimersByTimeAsync(ms)
    return outcome
  }

  it.each([
    ['is lost', lost],
    ['is an error of the server', answer(500)],
    ['says that it is still being executed', answer(409)],
  ])('is looked up when the answer %s', async (_, error) => {
    post.mockRejectedValue(error)
    get.mockResolvedValue(state('completed'))
    expect(await run()).toMatchObject({ id: 5, status: 'completed' })
    expect(post).toHaveBeenCalledTimes(1)
    expect(get).toHaveBeenCalledWith(`/me/${kind}s/5`, { timeout: 10_000 })
    expect(unconfirmedActions()).toEqual([])
  })

  it('is sent once more, under the same number, when it has not begun', async () => {
    post.mockRejectedValueOnce(lost).mockResolvedValue(state('completed'))
    get.mockResolvedValue(state('pending_verification'))
    expect(await run(2000)).toMatchObject({ status: 'completed' })
    expect(post.mock.calls.map(([path, body]) => [path, body])).toEqual(
      Array(2).fill([`/me/${kind}s/5/execute`, { challenge_id: 9 }])
    )
  })

  it('is refused when it has not begun and the approval has run out', async () => {
    const expired = answer(409, 'the approval has expired')
    post.mockRejectedValueOnce(lost).mockRejectedValue(expired)
    get.mockResolvedValue(state('pending_verification'))
    expect(await run(2000)).toBe(expired)
    expect(unconfirmedActions()).toEqual([])
  })

  it('is refused when there is no such transaction', async () => {
    const missing = answer(404)
    post.mockRejectedValue(missing)
    get.mockRejectedValue(missing)
    expect(await run()).toBe(missing)
  })

  it('tells why it failed', async () => {
    post.mockRejectedValue(answer(502))
    get.mockResolvedValue(state('failed', { failure_reason: 'insufficient balance' }))
    expect(await run()).toEqual(new Error('insufficient balance'))
    expect(unconfirmedActions()).toEqual([])
  })

  it('is not called finished while the bank works on it', async () => {
    post.mockRejectedValue(lost)
    get.mockResolvedValue(state('processing'))
    expect(await run(20_000)).toMatchObject({ status: 'processing' })
  })

  it.each([
    ['the network is gone', lost],
    ['a refusal cannot be checked', answer(409)],
  ])('stays unknown when %s, and is remembered', async (_, error) => {
    post.mockRejectedValue(error)
    get.mockRejectedValue(lost)
    expect(await run(17_000)).toBe('no answer yet')
    expect(await run(20_000)).toBeInstanceOf(UnknownResultError)
    expect(unconfirmedActions()).toMatchObject([
      { kind, unknown: true, transaction: { id: 5, challengeId: 9 } },
    ])
  })
})
