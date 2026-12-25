import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError } from 'axios'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { createPayment, executePayment } from '@/lib/api/payments'
import { createTransfer, executeTransfer } from '@/lib/api/transfers'
import { UnknownResultError } from '@/lib/unconfirmed'
import { createChallenge, getChallengeStatus, submitVerificationCode } from '@/lib/api/verification'
import { rootReducer } from '@/store'
import { InternalTransferView } from '@/views/payments/InternalTransferView'
import { NewPaymentView } from '@/views/payments/NewPaymentView'
import { CreateTransferView } from '@/views/transfers/CreateTransferView'

jest.mock('@/lib/api/accounts', () => ({
  getClientAccounts: jest.fn().mockResolvedValue({ accounts: [], total: 0 }),
}))
jest.mock('@/lib/api/payments', () => ({
  createPayment: jest.fn(),
  executePayment: jest.fn(),
  getPaymentPreview: jest.fn().mockResolvedValue({}),
  getPaymentRecipients: jest.fn().mockResolvedValue([]),
}))
jest.mock('@/lib/api/transfers', () => ({
  createTransfer: jest.fn(),
  executeTransfer: jest.fn(),
  getTransferPreview: jest.fn().mockResolvedValue({}),
}))
jest.mock('@/lib/api/verification')

const response = { status: 409, data: { error: { message: 'insufficient balance' } } }
const refused = new AxiosError('409', undefined, undefined, null, response as never)
const formData = { from_account_number: '1', to_account_number: '2', amount: '5' }
const state = rootReducer(undefined, { type: '@@init' })
const flow = { step: 'verification' as const, formData, transactionId: 7, codeRequested: true }

const views = [
  { name: 'a transfer', View: CreateTransferView, execute: jest.mocked(executeTransfer) },
  {
    name: 'an internal transfer',
    View: InternalTransferView,
    execute: jest.mocked(executeTransfer),
  },
  { name: 'a payment', View: NewPaymentView, execute: jest.mocked(executePayment) },
]

beforeEach(() => {
  jest.useFakeTimers()
  jest.clearAllMocks()
  jest.mocked(createChallenge).mockResolvedValue({ challenge_id: 9 } as never)
  jest.mocked(submitVerificationCode).mockResolvedValue({ success: true } as never)
})
afterEach(() => jest.useRealTimers())

const wait = (ms: number) => act(() => jest.advanceTimersByTimeAsync(ms))

describe.each(views)('$name that the bank refuses', ({ View, execute }) => {
  const open = async () => {
    const user = userEvent.setup({ advanceTimers: jest.advanceTimersByTime })
    execute.mockRejectedValue(refused)
    renderWithProviders(<View />, {
      preloadedState: {
        transfer: { ...state.transfer, ...flow },
        payment: { ...state.payment, ...flow },
      },
    })
    await wait(0)
    return user
  }

  it('is sent once after a code, and the reason is shown', async () => {
    jest.mocked(getChallengeStatus).mockResolvedValue({ status: 'pending' } as never)
    const user = await open()
    await user.type(screen.getByLabelText(/verification code/i), '111111')
    jest.mocked(getChallengeStatus).mockResolvedValue({ status: 'verified' } as never)
    await user.click(screen.getByRole('button', { name: 'Confirm' }))
    await wait(10_000)
    expect(await screen.findByText(/execution failed\. insufficient balance/i)).toBeInTheDocument()
    expect(execute).toHaveBeenCalledTimes(1)
  })

  it('is sent once when the phone approves while the code is on its way', async () => {
    jest.mocked(getChallengeStatus).mockResolvedValue({ status: 'pending' } as never)
    jest
      .mocked(submitVerificationCode)
      .mockImplementation(
        () => new Promise((done) => setTimeout(() => done({ success: true } as never), 5000))
      )
    const user = await open()
    await user.type(screen.getByLabelText(/verification code/i), '111111')
    await user.click(screen.getByRole('button', { name: 'Confirm' }))
    jest.mocked(getChallengeStatus).mockResolvedValue({ status: 'verified' } as never)
    await wait(15_000)
    expect(execute).toHaveBeenCalledTimes(1)
  })

  it('is sent once after an approval on the phone', async () => {
    jest.mocked(getChallengeStatus).mockResolvedValue({ status: 'verified' } as never)
    await open()
    await wait(10_000)
    expect(await screen.findByText(/execution failed\. insufficient balance/i)).toBeInTheDocument()
    expect(execute).toHaveBeenCalledTimes(1)
  })
})

it.each(views)('$name can be tried again with a new approval', async ({ View, execute }) => {
  jest.mocked(getChallengeStatus).mockResolvedValue({ status: 'verified' } as never)
  execute.mockRejectedValueOnce(refused).mockResolvedValue({} as never)
  jest.mocked(createTransfer).mockResolvedValue({ id: 8 } as never)
  jest.mocked(createPayment).mockResolvedValue({ id: 8 } as never)
  const user = userEvent.setup({ advanceTimers: jest.advanceTimersByTime })
  renderWithProviders(<View />, {
    preloadedState: {
      transfer: { ...state.transfer, ...flow },
      payment: { ...state.payment, ...flow },
    },
  })
  await wait(0)
  await screen.findByText(/insufficient balance/i)
  // The approval is used up, so no code can work here.
  expect(screen.queryByRole('button', { name: 'Confirm' })).not.toBeInTheDocument()
  expect(screen.queryByLabelText(/verification code/i)).not.toBeInTheDocument()
  expect(screen.queryByText(/waiting for mobile app/i)).not.toBeInTheDocument()

  jest.mocked(createChallenge).mockResolvedValue({ challenge_id: 10 } as never)
  await user.click(screen.getByRole('button', { name: 'Back' }))
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  await wait(3000)
  await waitFor(() => expect(execute).toHaveBeenLastCalledWith(8, 10))
  expect(await screen.findByText(/successful!/)).toBeInTheDocument()
})

it.each(views)('$name with an unknown result offers no second try', async ({ View, execute }) => {
  jest.mocked(getChallengeStatus).mockResolvedValue({ status: 'verified' } as never)
  execute.mockRejectedValue(new UnknownResultError())
  renderWithProviders(<View />, {
    preloadedState: {
      transfer: { ...state.transfer, ...flow },
      payment: { ...state.payment, ...flow },
    },
  })
  await wait(10_000)
  expect(screen.getByText(/do not repeat it yet/i)).toBeInTheDocument()
  expect(screen.queryByRole('button')).not.toBeInTheDocument()
  expect(screen.queryByText(/confirm once more/i)).not.toBeInTheDocument()
  expect(execute).toHaveBeenCalledTimes(1)
})
