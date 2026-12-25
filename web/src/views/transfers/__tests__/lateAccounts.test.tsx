import { act, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { getClientAccounts } from '@/lib/api/accounts'
import { createQueryClient } from '@/lib/queryClient'
import { CardRequestView } from '@/views/cards/CardRequestView'
import { CreateTransferView } from '@/views/transfers/CreateTransferView'

jest.mock('@/lib/api/accounts', () => ({ getClientAccounts: jest.fn() }))

beforeEach(() => jest.useFakeTimers())
afterEach(() => jest.useRealTimers())

const wait = (ms: number) => act(() => jest.advanceTimersByTimeAsync(ms))

// The accounts could not be loaded, and the page asks for them again every few seconds.
const openWithoutAccounts = async (view: React.ReactElement) => {
  jest.mocked(getClientAccounts).mockRejectedValue(new Error('no answer'))
  renderWithProviders(
    <QueryClientProvider client={createQueryClient()}>{view}</QueryClientProvider>
  )
  await wait(2000) // the first try and its repetition
}
const askAgain = async () => {
  jest
    .mocked(getClientAccounts)
    .mockImplementation(
      () =>
        new Promise((answer) => setTimeout(() => answer({ accounts: [], total: 0 } as never), 1000))
    )
  await wait(10_000)
}

it('a transfer keeps its amount while the accounts are asked for again', async () => {
  await openWithoutAccounts(<CreateTransferView />)
  const user = userEvent.setup({ advanceTimers: jest.advanceTimersByTime })
  await user.type(screen.getByLabelText('Amount'), '250')
  await askAgain()
  expect(screen.getByLabelText('Amount')).toHaveValue('250')
})

it('the card request is not drawn again while the accounts are asked for again', async () => {
  await openWithoutAccounts(<CardRequestView />)
  const cardType = screen.getByLabelText('Card Type')
  await askAgain()
  expect(cardType).toBeInTheDocument()
})
