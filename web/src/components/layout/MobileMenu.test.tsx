import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { createMockAuthState } from '@/__tests__/fixtures/auth-fixtures'
import { MobileMenu } from './MobileMenu'

async function openMenu() {
  const user = userEvent.setup()
  renderWithProviders(<MobileMenu />, { preloadedState: { auth: createMockAuthState() } })
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  await user.tab()
  await user.keyboard('{Enter}')
  return { user, menu: await screen.findByRole('dialog', { name: 'Menu' }) }
}

describe('MobileMenu', () => {
  it('opens with the keyboard and shows the links of the user', async () => {
    const { menu } = await openMenu()
    expect(within(menu).getByRole('link', { name: 'Securities' })).toBeInTheDocument()
    expect(within(menu).getByRole('button', { name: 'Log Out' })).toBeInTheDocument()
  })

  it('closes after a choice', async () => {
    const { user, menu } = await openMenu()
    await user.click(within(menu).getByRole('link', { name: 'Securities' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('closes with Escape', async () => {
    const { user } = await openMenu()
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })
})
