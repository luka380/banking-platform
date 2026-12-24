import { useCallback } from 'react'
import { useActuaries } from '@/hooks/useActuaries'
import { useAllClients } from '@/hooks/useClients'
import { useFunds } from '@/hooks/useFunds'
import type { Order } from '@/types/order'

/** Says for whom an order is and which employee placed it: "Ana Anic (by Marko Markovic)". */
export function useOrderOwner(): (order: Order) => string {
  const { data: clients } = useAllClients({ page_size: 500 })
  const { data: actuaries } = useActuaries({ page_size: 500 })
  const { data: funds } = useFunds({ page_size: 200 })

  return useCallback(
    (order) => {
      const client = clients?.clients.find((c) => c.id === order.user_id)
      const fund = funds?.funds.find((f) => f.rsd_account_id === order.account_id)
      const owner = client
        ? `${client.first_name} ${client.last_name}`
        : order.user_id
          ? `Client ${order.user_id}`
          : (fund?.name ?? 'The bank')
      if (!order.acting_employee_id) return owner
      const employee = actuaries?.actuaries.find((a) => a.employee_id === order.acting_employee_id)
      return `${owner} (by ${
        employee
          ? `${employee.first_name} ${employee.last_name}`
          : `employee ${order.acting_employee_id}`
      })`
    },
    [clients, actuaries, funds]
  )
}
