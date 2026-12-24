import { render, screen } from '@testing-library/react'
import { AccountActivityTable } from '@/views/accounts/components/AccountActivityTable'

const entry = {
  id: 1,
  entry_type: 'debit' as const,
  amount: '5000.5000',
  currency: 'RSD',
  balance_before: '10000.0000',
  balance_after: '4999.5000',
  description: 'Invest in fund #1 (saga=162fbce9-7182-4d23-a5aa-f532e283b0e9)',
  reference_type: '',
  reference_id: '',
  occurred_at: 1798081318,
}

describe('AccountActivityTable', () => {
  it('shows the amount with its sign and a description without the numbers of the server', () => {
    render(<AccountActivityTable entries={[entry]} />)
    expect(screen.getByText('-5,000.50 RSD')).toBeInTheDocument()
    expect(screen.getByText('Invest in fund #1')).toBeInTheDocument()
  })
})
