import { Input } from '@/components/ui/input'
import { MultiselectDropdown } from '@/components/ui/MultiselectDropdown'
import type { FilterFieldDef, FilterValues } from '@/types/filters'

interface FilterBarProps {
  fields: FilterFieldDef[]
  values: FilterValues
  onChange: (values: FilterValues) => void
}

export function FilterBar({ fields, values, onChange }: FilterBarProps) {
  const handleChange = (key: string, value: string | string[]) => {
    onChange({ ...values, [key]: value })
  }

  return (
    <div className="flex flex-wrap gap-3 items-center mb-4">
      {fields.map((field) => {
        if (field.type === 'multiselect') {
          return (
            <MultiselectDropdown
              key={field.key}
              label={field.label}
              options={field.options}
              selected={(values[field.key] as string[]) ?? []}
              onChange={(v) => handleChange(field.key, v)}
            />
          )
        }
        if (field.type === 'select') {
          return (
            <select
              key={field.key}
              aria-label={field.label}
              value={(values[field.key] as string) ?? ''}
              onChange={(e) => handleChange(field.key, e.target.value)}
              className="h-8 w-full rounded-lg border border-input bg-background px-2 text-sm sm:w-auto"
            >
              <option value="">{field.label}: all</option>
              {field.options.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </select>
          )
        }
        return (
          <Input
            key={field.key}
            type={field.type === 'date' ? 'date' : 'text'}
            inputMode={field.type === 'amount' ? 'decimal' : undefined}
            aria-label={field.label}
            placeholder={field.label}
            value={(values[field.key] as string) ?? ''}
            onChange={(e) => handleChange(field.key, e.target.value)}
            className="w-full sm:max-w-[200px]"
          />
        )
      })}
    </div>
  )
}
