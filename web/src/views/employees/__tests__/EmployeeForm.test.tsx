import { screen, waitFor } from '@testing-library/react'
import { GENDERS } from '@/lib/utils/constants'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { EmployeeForm } from '@/views/employees/components/EmployeeForm'
import { createMockEmployee } from '@/__tests__/fixtures/employee-fixtures'

const mockOnSubmit = jest.fn()

beforeEach(() => jest.clearAllMocks())

describe('EmployeeForm', () => {
  it('renders all required fields for create mode', () => {
    renderWithProviders(<EmployeeForm onSubmit={mockOnSubmit} isLoading={false} />)
    expect(screen.getByLabelText(/first name/i)).toBeInTheDocument()
    expect(screen.getByLabelText(/last name/i)).toBeInTheDocument()
    expect(screen.getByLabelText(/email/i)).toBeInTheDocument()
    expect(screen.getByLabelText(/username/i)).toBeInTheDocument()
  })

  it('pre-fills fields in edit mode', () => {
    const employee = createMockEmployee({ first_name: 'Jane', last_name: 'Doe' })
    renderWithProviders(
      <EmployeeForm onSubmit={mockOnSubmit} isLoading={false} employee={employee} />
    )
    expect(screen.getByLabelText(/first name/i)).toHaveValue('Jane')
    expect(screen.getByLabelText(/last name/i)).toHaveValue('Doe')
  })

  it('disables non-editable fields in edit mode', () => {
    const employee = createMockEmployee()
    renderWithProviders(
      <EmployeeForm onSubmit={mockOnSubmit} isLoading={false} employee={employee} />
    )
    expect(screen.getByLabelText(/first name/i)).toBeDisabled()
    expect(screen.getByLabelText(/email/i)).toBeDisabled()
    expect(screen.getByLabelText(/username/i)).toBeDisabled()
  })

  it('validates required fields in create mode', async () => {
    renderWithProviders(<EmployeeForm onSubmit={mockOnSubmit} isLoading={false} />)
    await userEvent.click(screen.getByRole('button', { name: /save/i }))
    await waitFor(() => {
      expect(mockOnSubmit).not.toHaveBeenCalled()
    })
  })

  it('renders gender as a dropdown, not a text input, in create mode', () => {
    renderWithProviders(<EmployeeForm onSubmit={mockOnSubmit} isLoading={false} />)
    expect(screen.queryByRole('textbox', { name: /gender/i })).not.toBeInTheDocument()
    expect(screen.getByText('Select gender')).toBeInTheDocument()
  })

  it('pre-fills gender dropdown in edit mode', () => {
    const employee = createMockEmployee({ gender: 'Female' })
    renderWithProviders(
      <EmployeeForm onSubmit={mockOnSubmit} isLoading={false} employee={employee} />
    )
    expect(screen.getByText('Female')).toBeInTheDocument()
  })

  it('keeps a gender the list does not know instead of storing another one', async () => {
    const employee = createMockEmployee({ gender: 'M' })
    renderWithProviders(
      <EmployeeForm onSubmit={mockOnSubmit} isLoading={false} employee={employee} />
    )
    await userEvent.click(screen.getByRole('button', { name: /save/i }))
    await waitFor(() => {
      expect(mockOnSubmit).toHaveBeenCalledWith(expect.objectContaining({ gender: 'M' }))
    })
  })

  it('does not invent a gender for an employee without one', async () => {
    const employee = createMockEmployee({ gender: '' })
    renderWithProviders(
      <EmployeeForm onSubmit={mockOnSubmit} isLoading={false} employee={employee} />
    )
    await userEvent.click(screen.getByRole('button', { name: /save/i }))
    await waitFor(() => expect(mockOnSubmit).toHaveBeenCalled())
    expect(mockOnSubmit.mock.calls[0][0].gender).toBeUndefined()
  })

  it('offers only Male, Female and Other as genders', () => {
    expect(GENDERS).toEqual(['Male', 'Female', 'Other'])
  })

  it('displays role label with spaces between words in edit mode', async () => {
    const employee = createMockEmployee({ role: 'EmployeeBasic' })
    renderWithProviders(
      <EmployeeForm onSubmit={mockOnSubmit} isLoading={false} employee={employee} />
    )
    const roleCombobox = screen.getByRole('combobox', { name: /^role$/i })
    await userEvent.click(roleCombobox)
    expect(screen.queryAllByText('Employee Basic').length).toBeGreaterThan(0)
  })

  it('disables gender dropdown when readOnly', () => {
    const employee = createMockEmployee({ gender: 'Male' })
    renderWithProviders(
      <EmployeeForm onSubmit={mockOnSubmit} isLoading={false} employee={employee} readOnly />
    )
    const genderTrigger = screen.getByRole('combobox', { name: /gender/i })
    expect(genderTrigger).toBeDisabled()
  })
})
