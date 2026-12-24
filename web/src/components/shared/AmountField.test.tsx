import { render, screen } from '@testing-library/react'
import { AmountField } from './AmountField'
import { rateSchema } from '@/lib/utils/validation'

describe('AmountField', () => {
  it('accepts an amount with decimals', () => {
    render(<AmountField id="a" label="Limit" value="1000.50" onChange={jest.fn()} />)
    expect(screen.getByLabelText('Limit')).toHaveValue('1000.50')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it.each(['-5', 'abc', '1.555', '1,50'])('says what is wrong with "%s"', (value) => {
    render(<AmountField id="a" label="Limit" value={value} onChange={jest.fn()} />)
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a number with at most two decimals')
  })

  it('accepts four decimals for a rate', () => {
    render(
      <AmountField id="a" label="Rate" value="0.1255" onChange={jest.fn()} schema={rateSchema} />
    )
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
})
