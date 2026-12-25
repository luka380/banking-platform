import { act, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError } from 'axios'
import { Link } from 'react-router-dom'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { UnconfirmedDialog } from '@/components/shared/UnconfirmedDialog'
import { apiClient } from '@/lib/api/axios'
import { tracked, unconfirmedActions, type ActionKind } from '@/lib/unconfirmed'

jest.mock('@/lib/api/axios', () => ({ apiClient: { get: jest.fn(), post: jest.fn() } }))

const post = jest.mocked(apiClient.post)
const get = jest.mocked(apiClient.get)
const lost = new AxiosError('Network Error', 'ERR_NETWORK')
const lose = (kind: ActionKind, transaction?: { id: number; challengeId: number }) =>
  tracked(kind, () => Promise.reject(lost), transaction).catch(() => {})
const wait = (ms: number) => act(() => jest.advanceTimersByTimeAsync(ms))
const user = () => userEvent.setup({ advanceTimers: jest.advanceTimersByTime })

beforeEach(() => {
  jest.useFakeTimers()
  localStorage.clear()
  post.mockReset().mockRejectedValue(lost)
  get.mockReset().mockRejectedValue(lost)
})
afterEach(() => jest.useRealTimers())

it('is not there when everything was answered', () => {
  renderWithProviders(<UnconfirmedDialog />)
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

it.each([
  ['payment', '/payments/new'],
  ['transfer', '/transfers/new'],
  ['transfer', '/payments/transfer'],
] as const)('goes on asking for a %s on %s until the bank answers', async (kind, route) => {
  await lose(kind, { id: 5, challengeId: 9 })
  renderWithProviders(<UnconfirmedDialog />, { route })
  await wait(120_000)
  expect(screen.getByText(`We do not know yet whether your ${kind} was made`)).toBeInTheDocument()
  expect(screen.getAllByRole('button')).toHaveLength(1)

  get.mockResolvedValue({ data: { id: 5, status: 'completed' } })
  await wait(5000)
  expect(screen.getByText(`Your ${kind} was made`)).toBeInTheDocument()
  await user().click(screen.getByRole('button', { name: `Open my ${kind}s` }))
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(unconfirmedActions()).toEqual([])
})

it('says when no money has moved', async () => {
  await lose('payment', { id: 5, challengeId: 9 })
  get.mockResolvedValue({ data: { id: 5, status: 'failed', failure_reason: 'Too little money.' } })
  renderWithProviders(<UnconfirmedDialog />, { route: '/payments/new' })
  await wait(0)
  expect(screen.getByText('Your payment was not made')).toBeInTheDocument()
  expect(screen.getByText(/Too little money\. No money has moved/)).toBeInTheDocument()
})

it('lets the user look at the payments and stays in front of a new one', async () => {
  await lose('payment', { id: 5, challengeId: 9 })
  renderWithProviders(<UnconfirmedDialog />, { route: '/payments/new' })
  await wait(0)
  await user().click(screen.getByRole('button', { name: 'Open my payments' }))
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(unconfirmedActions()).toHaveLength(1)
})

it('sends whoever may have bought something to the list, and repeats nothing', async () => {
  await lose('order')
  renderWithProviders(<UnconfirmedDialog />, { route: '/securities/order/new' })
  await wait(60_000)
  expect(screen.getByText('We do not know whether your order was placed')).toBeInTheDocument()
  expect(post).not.toHaveBeenCalled()
  await user().click(screen.getByRole('button', { name: 'Open my orders' }))
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

describe('while the bank has not answered yet', () => {
  const visit = async (label: string) => {
    await user().click(screen.getByRole('link', { name: label, hidden: true }))
    await wait(0)
  }
  const send = (kind: ActionKind, transaction?: { id: number; challengeId: number }) => {
    let answer = () => {}
    const sent = new Promise<void>((done) => (answer = done))
    void tracked(kind, () => sent, transaction)
    renderWithProviders(
      <>
        <UnconfirmedDialog />
        <Link to="/home">Away</Link>
        <Link to="/payments/new">New payment</Link>
      </>,
      { route: '/payments/new' }
    )
    return answer
  }

  it('is quiet on the page that waits, and there for whoever comes back to pay', async () => {
    const answer = send('payment', { id: 5, challengeId: 9 })
    get.mockResolvedValue({ data: { id: 5, status: 'processing' } })
    await wait(30_000)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    await visit('Away')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    await visit('New payment')
    expect(screen.getByText(/whether your payment was made/)).toBeInTheDocument()
    answer()
    await wait(0)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('speaks up for an order only when the answer takes long', async () => {
    send('order')
    await wait(30_000)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    await visit('Away')
    await wait(20_000)
    expect(screen.getByText('We do not know whether your order was placed')).toBeInTheDocument()
  })

  it('does not disturb whoever leaves the page a moment before the answer', async () => {
    const answer = send('order')
    await visit('Away')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    answer()
    await wait(60_000)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})
