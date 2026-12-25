import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { EditClientForm } from '@/views/clients/components/EditClientForm'
import { createMockClient } from '@/__tests__/fixtures/client-fixtures'

describe('EditClientForm', () => {
  it('renders form pre-filled with client data', () => {
    const client = createMockClient()
    renderWithProviders(<EditClientForm client={client} onSubmit={jest.fn()} submitting={false} />)
    expect(screen.getByDisplayValue('Petar')).toBeInTheDocument()
    expect(screen.getByDisplayValue('Petrović')).toBeInTheDocument()
    expect(screen.getByDisplayValue('petar@test.com')).toBeInTheDocument()
  })

  it('calls onSubmit with changed data when submitted', async () => {
    const onSubmit = jest.fn()
    const client = createMockClient()
    renderWithProviders(<EditClientForm client={client} onSubmit={onSubmit} submitting={false} />)
    const firstNameInput = screen.getByDisplayValue('Petar')
    await userEvent.clear(firstNameInput)
    await userEvent.type(firstNameInput, 'Nikola')
    await userEvent.click(screen.getByRole('button', { name: /save/i }))
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({ first_name: 'Nikola' }),
      expect.anything()
    )
  })

  // The record is read again every few seconds, and somebody else may have changed it.
  it('keeps what was typed when a newer record arrives', async () => {
    const client = createMockClient()
    const form = (c: typeof client) => (
      <EditClientForm client={c} onSubmit={jest.fn()} submitting={false} />
    )
    const { rerender } = renderWithProviders(form(client))
    const firstName = screen.getByLabelText('First Name')
    await userEvent.clear(firstName)
    await userEvent.type(firstName, 'Nikola')
    rerender(form({ ...client, address: 'New Street 5' }))
    expect(await screen.findByDisplayValue('New Street 5')).toBeInTheDocument()
    expect(firstName).toHaveValue('Nikola')
  })

  it('shows loading state when submitting=true', () => {
    const client = createMockClient()
    renderWithProviders(<EditClientForm client={client} onSubmit={jest.fn()} submitting={true} />)
    expect(screen.getByRole('button', { name: /saving/i })).toBeDisabled()
  })
})
