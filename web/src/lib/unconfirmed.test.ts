import { AxiosError } from 'axios'
import { apiClient } from '@/lib/api/axios'
import { createAccount } from '@/lib/api/accounts'
import { createCard, createVirtualCard, requestCard } from '@/lib/api/cards'
import { investInFund, redeemFromFund } from '@/lib/api/funds'
import { createLoanRequest } from '@/lib/api/loans'
import { createOrder, createOrderOnBehalf, createOrderOnBehalfFund } from '@/lib/api/orders'
import { createRecurringOrder } from '@/lib/api/recurringOrders'
import { createOptionOrder } from '@/lib/api/securities'

jest.mock('@/lib/api/axios', () => ({ apiClient: { get: jest.fn(), post: jest.fn() } }))

const post = jest.mocked(apiClient.post)
const lost = new AxiosError('Network Error', 'ERR_NETWORK')
const answer = (status: number) =>
  new AxiosError(`${status}`, undefined, undefined, null, { status, data: {} } as never)
const signIn = (id: number) =>
  sessionStorage.setItem(
    'access_token',
    `x.${btoa(JSON.stringify({ principal_id: id, principal_type: 'client' }))}.x`
  )

/** The page as it is after a reload: only the storage of the browser is left. */
const reloaded = (): string[] => {
  let kinds: string[] = []
  jest.isolateModules(() => {
    const { unconfirmedActions } =
      jest.requireActual<typeof import('@/lib/unconfirmed')>('@/lib/unconfirmed')
    kinds = unconfirmedActions().map((action) => action.kind)
  })
  return kinds
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  signIn(1)
  post.mockReset()
})
afterEach(() => jest.useRealTimers())

const any = {} as never

it.each([
  ['order', () => createOrder(any)],
  ['order', () => createOrderOnBehalf(any)],
  ['order', () => createOrderOnBehalfFund(any)],
  ['order', () => createOptionOrder(1, any)],
  ['recurringOrder', () => createRecurringOrder(any)],
  ['fundInvestment', () => investInFund(1, any)],
  ['fundPayout', () => redeemFromFund(1, any)],
  ['loanRequest', () => createLoanRequest({ amount: '1' } as never)],
  ['cardRequest', () => requestCard('1')],
  ['virtualCard', () => createVirtualCard(any)],
  ['card', () => createCard(any)],
  ['account', () => createAccount(any)],
])('remembers a %s without an answer, and sends it once', async (kind, send) => {
  const keys = new Set<unknown>()
  for (const error of [lost, answer(500), answer(504)]) {
    localStorage.clear()
    post.mockReset().mockRejectedValue(error)
    await expect(send()).rejects.toThrow('It may have been done')
    expect(post).toHaveBeenCalledTimes(1)
    expect(reloaded()).toEqual([kind])
    keys.add(post.mock.calls[0][2]?.headers?.['Idempotency-Key'])
  }
  // The bank recognizes a request that the browser repeats, and takes a new click for a new one.
  expect(keys.size).toBe(3)
  expect(keys).not.toContain(undefined)
})

it('forgets what was done or refused', async () => {
  post.mockResolvedValueOnce({ data: {} })
  await createOrder(any)
  const refused = answer(409)
  post.mockRejectedValueOnce(refused)
  await expect(createOrder(any)).rejects.toBe(refused)
  expect(reloaded()).toEqual([])
})

it('knows after a reload what was on its way', () => {
  post.mockReturnValue(new Promise(() => {}))
  void createOrder(any)
  expect(reloaded()).toEqual(['order'])
})

it('gives another tab a minute to get its answer', () => {
  jest.useFakeTimers()
  post.mockReturnValue(new Promise(() => {}))
  void createOrder(any)
  sessionStorage.removeItem('tab_id')
  expect(reloaded()).toEqual([])
  jest.advanceTimersByTime(61_000)
  expect(reloaded()).toEqual(['order'])
})

it('does not tell another user', async () => {
  post.mockRejectedValue(lost)
  await expect(createOrder(any)).rejects.toThrow()
  signIn(2)
  expect(reloaded()).toEqual([])
})
