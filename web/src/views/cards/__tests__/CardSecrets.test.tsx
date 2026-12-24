import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { createMockCard } from '@/__tests__/fixtures/card-fixtures'
import { CreateVirtualCardDialog } from '@/views/cards/components/CreateVirtualCardDialog'
import { VerifyCardPinDialog } from '@/views/cards/components/VerifyCardPinDialog'
import * as cardsApi from '@/lib/api/cards'
import type { Account } from '@/types/account'

jest.mock('@/lib/api/cards')

describe('card number and CVV', () => {
  beforeEach(() => jest.clearAllMocks())

  it('loads the full number only after the right PIN', async () => {
    const user = userEvent.setup()
    jest.mocked(cardsApi.getCardNumber).mockResolvedValue('4111111111111234')
    jest
      .mocked(cardsApi.verifyCardPin)
      .mockResolvedValueOnce({ valid: false, message: '' })
      .mockResolvedValueOnce({ valid: true, message: '' })
    renderWithProviders(
      <VerifyCardPinDialog
        open
        onOpenChange={jest.fn()}
        card={createMockCard({ card_number: '411111XXXXXX1234' })}
        holderName="Ana Anic"
      />
    )

    await user.type(screen.getByLabelText('PIN'), '0000')
    await user.click(screen.getByRole('button', { name: 'Verify' }))
    expect(cardsApi.getCardNumber).not.toHaveBeenCalled()

    await user.type(screen.getByLabelText('PIN'), '1234')
    await user.click(screen.getByRole('button', { name: 'Verify' }))
    expect(await screen.findByText('4111 1111 1111 1234')).toBeInTheDocument()
    expect(screen.getByText('Ana Anic')).toBeInTheDocument()
    expect(screen.queryByText('CVV')).not.toBeInTheDocument()
  })

  it('shows the CVV once, when the virtual card is issued', async () => {
    const user = userEvent.setup()
    jest.mocked(cardsApi.createVirtualCard).mockResolvedValue({ cvv: '739' } as never)
    renderWithProviders(
      <CreateVirtualCardDialog
        open
        onOpenChange={jest.fn()}
        accounts={[
          { id: 1, account_number: '1', account_name: 'A', currency_code: 'RSD' } as Account,
        ]}
        ownerId={1}
      />
    )
    await user.click(screen.getByRole('button', { name: 'Create' }))
    expect(await screen.findByText('739')).toBeInTheDocument()
  })
})
