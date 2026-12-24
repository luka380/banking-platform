import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from '@/components/ui/select'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { formatAccountOption } from '@/lib/utils/format'
import type { Account } from '@/types/account'
import type { CardBrand } from '@/types/card'

const CARD_BRAND_OPTIONS: { value: CardBrand; label: string }[] = [
  { value: 'VISA', label: 'Visa' },
  { value: 'MASTERCARD', label: 'MasterCard' },
  { value: 'DINACARD', label: 'DinaCard' },
]

interface CardRequestFormProps {
  accounts: Account[]
  onSubmit: (accountNumber: string, cardBrand: CardBrand) => void
  loading: boolean
}

export function CardRequestForm({ accounts, onSubmit, loading }: CardRequestFormProps) {
  const [selected, setSelected] = useState<string>('')
  const [cardBrand, setCardBrand] = useState<CardBrand | ''>('')

  const account = accounts.find((acc) => acc.account_number === selected)

  return (
    <Card>
      <CardHeader>
        <CardTitle>Request New Card</CardTitle>
      </CardHeader>
      <CardContent className="space-y-4">
        <div>
          <Label>Account</Label>
          <Select value={selected} onValueChange={(v) => setSelected(v ?? '')}>
            <SelectTrigger aria-label="Account" className="w-full">
              <SelectValue>{account ? formatAccountOption(account) : 'Select account'}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              {accounts.map((acc) => (
                <SelectItem key={acc.account_number} value={acc.account_number}>
                  {formatAccountOption(acc)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>

        <div>
          <Label>Card Type</Label>
          <Select value={cardBrand} onValueChange={(v) => setCardBrand(v as CardBrand)}>
            <SelectTrigger aria-label="Card Type">
              <SelectValue>
                {CARD_BRAND_OPTIONS.find((opt) => opt.value === cardBrand)?.label ??
                  'Select card type'}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              {CARD_BRAND_OPTIONS.map((opt) => (
                <SelectItem key={opt.value} value={opt.value}>
                  {opt.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>

        <Button
          onClick={() => selected && cardBrand && onSubmit(selected, cardBrand)}
          disabled={!selected || !cardBrand || loading}
          className="w-full"
        >
          {loading ? 'Sending request...' : 'Request'}
        </Button>
      </CardContent>
    </Card>
  )
}
