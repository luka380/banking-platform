import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { BackendSelector } from '@/views/auth/components/BackendSelector'
import { STORAGE_KEY_PRESET, STORAGE_KEY_CUSTOM_URL, DEFAULT_HOST } from '@/lib/api/backendHost'

describe('BackendSelector', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('shows the own server by default and no other named server', async () => {
    renderWithProviders(<BackendSelector />)

    expect(screen.getByText(/^server$/i)).toBeInTheDocument()
    expect(screen.getByRole('combobox')).toHaveTextContent(DEFAULT_HOST)
    await userEvent.click(screen.getByRole('combobox'))
    const options = await screen.findAllByRole('option')
    expect(options.map((o) => o.textContent)).toEqual([
      expect.stringContaining(DEFAULT_HOST),
      expect.stringMatching(/another server/i),
    ])
  })

  it('shows a URL input for another server and saves it via Apply', async () => {
    renderWithProviders(<BackendSelector />)

    await userEvent.click(screen.getByRole('combobox'))
    await userEvent.click(await screen.findByRole('option', { name: /another server/i }))

    const input = await screen.findByLabelText(/server address/i)
    await userEvent.clear(input)
    await userEvent.type(input, 'https://staging.example.com')
    await userEvent.click(screen.getByRole('button', { name: /apply/i }))

    await waitFor(() => {
      expect(localStorage.getItem(STORAGE_KEY_PRESET)).toBe('custom')
    })
    expect(localStorage.getItem(STORAGE_KEY_CUSTOM_URL)).toBe('https://staging.example.com')
  })

  it('shows a validation error when the custom URL is invalid', async () => {
    renderWithProviders(<BackendSelector />)

    await userEvent.click(screen.getByRole('combobox'))
    await userEvent.click(await screen.findByRole('option', { name: /another server/i }))

    const input = await screen.findByLabelText(/server address/i)
    await userEvent.clear(input)
    await userEvent.type(input, 'not-a-url')
    await userEvent.click(screen.getByRole('button', { name: /apply/i }))

    expect(await screen.findByText(/starts with http/i)).toBeInTheDocument()
    expect(localStorage.getItem(STORAGE_KEY_PRESET)).not.toBe('custom')
  })

  it('goes back to the own server when the user picks it', async () => {
    localStorage.setItem(STORAGE_KEY_PRESET, 'custom')
    localStorage.setItem(STORAGE_KEY_CUSTOM_URL, 'https://staging.example.com')
    const onHostChange = jest.fn()
    renderWithProviders(<BackendSelector onHostChange={onHostChange} />)

    await userEvent.click(screen.getByRole('combobox'))
    await userEvent.click(await screen.findByRole('option', { name: /this bank/i }))

    await waitFor(() => expect(onHostChange).toHaveBeenCalledWith(DEFAULT_HOST))
    expect(localStorage.getItem(STORAGE_KEY_PRESET)).toBe('default')
  })
})
