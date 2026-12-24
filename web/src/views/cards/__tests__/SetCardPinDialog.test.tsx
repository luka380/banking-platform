import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { SetCardPinDialog } from '@/views/cards/components/SetCardPinDialog'
import { createMockCard } from '@/__tests__/fixtures/card-fixtures'
import { notifyError } from '@/lib/errors'
import * as useCardsHook from '@/hooks/useCards'

jest.mock('@/hooks/useCards')
jest.mock('@/lib/errors', () => ({
  notifySuccess: jest.fn(),
  notifyError: jest.fn(),
}))

const mockCardWithPin = createMockCard({ has_pin: true })

describe('SetCardPinDialog', () => {
  const onOpenChange = jest.fn()
  const mockSetPinMutate = jest.fn()

  beforeEach(() => {
    jest.clearAllMocks()
    jest.mocked(useCardsHook.useMyCard).mockReturnValue({
      data: mockCardWithPin,
      isLoading: false,
    } as any)
    jest.mocked(useCardsHook.useSetCardPin).mockReturnValue({
      mutate: mockSetPinMutate,
      isPending: false,
    } as any)
  })

  it('renders a current PIN field', () => {
    renderWithProviders(<SetCardPinDialog open onOpenChange={onOpenChange} cardId={1} />)
    expect(screen.getByLabelText(/current pin/i)).toBeInTheDocument()
  })

  it('renders new PIN and confirm PIN fields', () => {
    renderWithProviders(<SetCardPinDialog open onOpenChange={onOpenChange} cardId={1} />)
    expect(screen.getByLabelText(/new pin/i)).toBeInTheDocument()
    expect(screen.getByLabelText(/confirm pin/i)).toBeInTheDocument()
  })

  it('Save PIN button is disabled when fields are empty', () => {
    renderWithProviders(<SetCardPinDialog open onOpenChange={onOpenChange} cardId={1} />)
    expect(screen.getByRole('button', { name: /save pin/i })).toBeDisabled()
  })

  it('sends the current PIN together with the new one', async () => {
    const user = userEvent.setup()
    renderWithProviders(<SetCardPinDialog open onOpenChange={onOpenChange} cardId={1} />)

    await user.type(screen.getByLabelText(/current pin/i), '1234')
    await user.type(screen.getByLabelText(/^new pin/i), '5678')
    await user.type(screen.getByLabelText(/confirm pin/i), '5678')
    await user.click(screen.getByRole('button', { name: /save pin/i }))

    expect(mockSetPinMutate).toHaveBeenCalledWith(
      { cardId: 1, pin: '5678', currentPin: '1234' },
      expect.objectContaining({ onSuccess: expect.any(Function), onError: expect.any(Function) })
    )
  })

  it('shows an inline error only when the current PIN is wrong', async () => {
    const user = userEvent.setup()
    const answer = (status: number) =>
      mockSetPinMutate.mockImplementationOnce(
        (_vars: unknown, { onError }: { onError: (err: unknown) => void }) =>
          onError(Object.assign(new Error(), { isAxiosError: true, response: { status } }))
      )
    renderWithProviders(<SetCardPinDialog open onOpenChange={onOpenChange} cardId={1} />)
    await user.type(screen.getByLabelText(/current pin/i), '9999')
    await user.type(screen.getByLabelText(/^new pin/i), '1234')
    await user.type(screen.getByLabelText(/confirm pin/i), '1234')

    answer(409)
    await user.click(screen.getByRole('button', { name: /save pin/i }))
    expect(notifyError).toHaveBeenCalled()
    expect(screen.queryByText(/incorrect current pin/i)).not.toBeInTheDocument()

    answer(400)
    await user.click(screen.getByRole('button', { name: /save pin/i }))
    expect(screen.getByText(/incorrect current pin/i)).toBeInTheDocument()
    expect(onOpenChange).not.toHaveBeenCalled()
  })

  it('shows PIN mismatch error when confirm does not match new PIN', async () => {
    const user = userEvent.setup()
    renderWithProviders(<SetCardPinDialog open onOpenChange={onOpenChange} cardId={1} />)

    await user.type(screen.getByLabelText(/^new pin/i), '1234')
    await user.type(screen.getByLabelText(/confirm pin/i), '5678')

    expect(screen.getByText(/pins do not match/i)).toBeInTheDocument()
  })

  it('closes dialog on successful PIN change', async () => {
    const user = userEvent.setup()

    mockSetPinMutate.mockImplementation(
      (_vars: unknown, { onSuccess }: { onSuccess: () => void }) => {
        onSuccess()
      }
    )

    renderWithProviders(<SetCardPinDialog open onOpenChange={onOpenChange} cardId={1} />)

    await user.type(screen.getByLabelText(/current pin/i), '1234')
    await user.type(screen.getByLabelText(/^new pin/i), '5678')
    await user.type(screen.getByLabelText(/confirm pin/i), '5678')

    await user.click(screen.getByRole('button', { name: /save pin/i }))

    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  describe('when the card has no PIN yet (card.has_pin is false)', () => {
    beforeEach(() => {
      jest.mocked(useCardsHook.useMyCard).mockReturnValue({
        data: { ...mockCardWithPin, has_pin: false },
        isLoading: false,
      } as any)
    })

    it('does NOT render a current PIN field', () => {
      renderWithProviders(<SetCardPinDialog open onOpenChange={onOpenChange} cardId={1} />)
      expect(screen.queryByLabelText(/current pin/i)).not.toBeInTheDocument()
    })

    it('shows the "Set card PIN" title', () => {
      renderWithProviders(<SetCardPinDialog open onOpenChange={onOpenChange} cardId={1} />)
      expect(screen.getByRole('heading', { name: /set card pin/i })).toBeInTheDocument()
    })

    it('sends only the new PIN', async () => {
      const user = userEvent.setup()
      mockSetPinMutate.mockImplementation(
        (_vars: unknown, { onSuccess }: { onSuccess: () => void }) => {
          onSuccess()
        }
      )

      renderWithProviders(<SetCardPinDialog open onOpenChange={onOpenChange} cardId={1} />)

      await user.type(screen.getByLabelText(/^new pin/i), '5678')
      await user.type(screen.getByLabelText(/confirm pin/i), '5678')
      await user.click(screen.getByRole('button', { name: /save pin/i }))

      expect(mockSetPinMutate).toHaveBeenCalledWith(
        { cardId: 1, pin: '5678' },
        expect.objectContaining({ onSuccess: expect.any(Function) })
      )
    })
  })
})
