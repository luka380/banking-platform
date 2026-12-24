import { fireEvent, screen, waitFor } from '@testing-library/react'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { createMockOrder } from '@/__tests__/fixtures/order-fixtures'
import { AdminOrdersView } from '@/views/orders/AdminOrdersView'
import * as actuariesApi from '@/lib/api/actuaries'
import * as clientsApi from '@/lib/api/clients'
import * as fundsApi from '@/lib/api/funds'
import * as ordersApi from '@/lib/api/orders'
import * as securitiesApi from '@/lib/api/securities'

jest.mock('@/lib/api/actuaries')
jest.mock('@/lib/api/clients')
jest.mock('@/lib/api/funds')
jest.mock('@/lib/api/orders')
jest.mock('@/lib/api/securities')

beforeEach(() => {
  jest.clearAllMocks()
  jest.mocked(securitiesApi.getStocks).mockResolvedValue({ stocks: [], total_count: 0 })
  jest.mocked(securitiesApi.getFutures).mockResolvedValue({ futures: [], total_count: 0 })
  jest.mocked(securitiesApi.getForexPairs).mockResolvedValue({ forex_pairs: [], total_count: 0 })
  jest.mocked(clientsApi.getClients).mockResolvedValue({
    clients: [{ id: 5, first_name: 'Ana', last_name: 'Anic' }],
    total: 1,
  } as never)
  jest.mocked(actuariesApi.getActuaries).mockResolvedValue({
    actuaries: [{ employee_id: 2, first_name: 'Marko', last_name: 'Markovic' }],
    total_count: 1,
  } as never)
  jest.mocked(fundsApi.getFunds).mockResolvedValue({
    funds: [{ id: 1, name: 'Balkan Growth', rsd_account_id: 16 }],
    total: 1,
  } as never)
  jest.mocked(ordersApi.getAllOrders).mockResolvedValue({
    orders: [
      createMockOrder({ id: 1, user_id: 5 }),
      createMockOrder({ id: 2, acting_employee_id: 2 }),
      createMockOrder({ id: 3, acting_employee_id: 2, account_id: 16 }),
    ],
    total_count: 3,
  })
})

describe('AdminOrdersView', () => {
  it('shows for whom every order is and who placed it', async () => {
    renderWithProviders(<AdminOrdersView />)
    expect(await screen.findByText('Ana Anic')).toBeInTheDocument()
    expect(await screen.findByText('The bank (by Marko Markovic)')).toBeInTheDocument()
    expect(await screen.findByText('Balkan Growth (by Marko Markovic)')).toBeInTheDocument()
  })

  it('filters the orders by status', async () => {
    renderWithProviders(<AdminOrdersView />)
    fireEvent.change(screen.getByLabelText('Status'), { target: { value: 'pending' } })
    await waitFor(() =>
      expect(ordersApi.getAllOrders).toHaveBeenLastCalledWith(
        expect.objectContaining({ status: 'pending', page: 1 })
      )
    )
  })
})
