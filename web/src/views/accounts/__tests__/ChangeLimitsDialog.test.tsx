import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { createMockAccount } from '@/__tests__/fixtures/account-fixtures'
import { ChangeLimitsDialog } from '@/views/accounts/components/ChangeLimitsDialog'
import * as accountsApi from '@/lib/api/accounts'
import * as verificationApi from '@/lib/api/verification'

jest.mock('@/lib/api/accounts')
jest.mock('@/lib/api/verification')

const account = createMockAccount({
  id: 7,
  daily_limit: '250000.0000',
  monthly_limit: '1000000.0000',
})
const onClose = jest.fn()

const daily = () => screen.getByLabelText(/daily limit/i)
const monthly = () => screen.getByLabelText(/monthly limit/i)

async function fill(input: HTMLElement, value: string) {
  await userEvent.clear(input)
  await userEvent.type(input, value)
}

async function reachVerification() {
  renderWithProviders(<ChangeLimitsDialog account={account} onClose={onClose} />)
  await fill(daily(), '300000.50')
  await userEvent.click(screen.getByRole('button', { name: /continue/i }))
  return screen.findByLabelText(/verification code/i)
}

beforeEach(() => {
  jest.clearAllMocks()
  jest.mocked(verificationApi.createChallenge).mockResolvedValue({
    challenge_id: 42,
    challenge_data: {},
    expires_at: '',
  })
  jest
    .mocked(verificationApi.getChallengeStatus)
    .mockResolvedValue({ status: 'pending' } as Awaited<
      ReturnType<typeof verificationApi.getChallengeStatus>
    >)
  jest
    .mocked(verificationApi.submitVerificationCode)
    .mockResolvedValue({ success: true, remaining_attempts: 3 })
  jest.mocked(accountsApi.updateAccountLimits).mockResolvedValue(account)
})

describe('ChangeLimitsDialog', () => {
  it('starts with the current limits, without needless zeros', () => {
    renderWithProviders(<ChangeLimitsDialog account={account} onClose={onClose} />)
    expect(daily()).toHaveValue('250000')
    expect(monthly()).toHaveValue('1000000')
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled()
  })

  it('starts a verification for the account', async () => {
    await reachVerification()
    expect(verificationApi.createChallenge).toHaveBeenCalledWith({
      source_service: 'account',
      source_id: 7,
      method: 'code_pull',
    })
    expect(accountsApi.updateAccountLimits).not.toHaveBeenCalled()
  })

  it('saves the limits with the code and the challenge', async () => {
    await userEvent.type(await reachVerification(), '123456')
    await userEvent.click(screen.getByRole('button', { name: /confirm/i }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(verificationApi.submitVerificationCode).toHaveBeenCalledWith(42, '123456')
    expect(accountsApi.updateAccountLimits).toHaveBeenCalledWith(7, {
      daily_limit: '300000.50',
      monthly_limit: '1000000',
      verification_code: '123456',
      challenge_id: 42,
    })
  })

  it('saves the limits when the change is approved on the phone', async () => {
    jest
      .mocked(verificationApi.getChallengeStatus)
      .mockResolvedValue({ status: 'verified' } as Awaited<
        ReturnType<typeof verificationApi.getChallengeStatus>
      >)
    renderWithProviders(<ChangeLimitsDialog account={account} onClose={onClose} />)
    await fill(daily(), '300000')
    await userEvent.click(screen.getByRole('button', { name: /continue/i }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(accountsApi.updateAccountLimits).toHaveBeenCalledWith(
      7,
      expect.objectContaining({ challenge_id: 42, verification_code: '' })
    )
  })

  it('shows a wrong code and saves nothing', async () => {
    jest
      .mocked(verificationApi.submitVerificationCode)
      .mockResolvedValue({ success: false, remaining_attempts: 2 })
    await userEvent.type(await reachVerification(), '000000')
    await userEvent.click(screen.getByRole('button', { name: /confirm/i }))
    expect(await screen.findByText('Invalid code. 2 attempts remaining.')).toBeInTheDocument()
    expect(accountsApi.updateAccountLimits).not.toHaveBeenCalled()
  })

  it('explains a wrong amount and a monthly limit below the daily one', async () => {
    renderWithProviders(<ChangeLimitsDialog account={account} onClose={onClose} />)
    await fill(daily(), '-5')
    expect(screen.getByText(/enter a number with at most two decimals/i)).toBeInTheDocument()
    await fill(daily(), '2000000')
    expect(screen.getByText(/cannot be lower than the daily limit/i)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled()
  })
})
