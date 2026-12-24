import { useForm, useWatch, Controller } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { AccountSelect } from '@/components/shared/AccountSelect'
import { AmountInput } from '@/components/shared/AmountInput'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { createInternalTransferSchema } from '@/lib/utils/validation'
import type { Account } from '@/types/account'
import type { z } from 'zod'

type FormValues = z.infer<typeof createInternalTransferSchema>

interface InternalTransferFormProps {
  accounts: Account[]
  onSubmit: (data: FormValues) => void
}

export function InternalTransferForm({ accounts, onSubmit }: InternalTransferFormProps) {
  const {
    register,
    handleSubmit,
    control,
    formState: { errors },
  } = useForm<FormValues>({
    resolver: zodResolver(createInternalTransferSchema),
  })

  const fromAccount = useWatch({ control, name: 'from_account_number' })
  const toAccounts = accounts.filter((a) => {
    const fromAcc = accounts.find((acc) => acc.account_number === fromAccount)
    return (
      a.account_number !== fromAccount && (!fromAcc || a.currency_code === fromAcc.currency_code)
    )
  })

  return (
    <Card>
      <CardHeader>
        <CardTitle>Transfer Funds</CardTitle>
      </CardHeader>
      <CardContent>
        <form onSubmit={handleSubmit(onSubmit)} className="space-y-4">
          <div>
            <Label htmlFor="from_account_number">From Account</Label>
            <Controller
              name="from_account_number"
              control={control}
              render={({ field }) => (
                <AccountSelect
                  id="from_account_number"
                  label="From Account"
                  accounts={accounts}
                  value={field.value}
                  onChange={field.onChange}
                />
              )}
            />
            {errors.from_account_number && (
              <p className="text-sm text-destructive">{errors.from_account_number.message}</p>
            )}
          </div>

          <div>
            <Label htmlFor="to_account_number">To Account</Label>
            <Controller
              name="to_account_number"
              control={control}
              render={({ field }) => (
                <AccountSelect
                  id="to_account_number"
                  label="To Account"
                  accounts={toAccounts}
                  value={field.value}
                  onChange={field.onChange}
                />
              )}
            />
            {errors.to_account_number && (
              <p className="text-sm text-destructive">{errors.to_account_number.message}</p>
            )}
          </div>

          <div>
            <Label htmlFor="amount">Amount</Label>
            <AmountInput id="amount" {...register('amount')} />
            {errors.amount && <p className="text-sm text-destructive">{errors.amount.message}</p>}
          </div>

          <div>
            <Label htmlFor="payment_purpose">Description (optional)</Label>
            <Input id="payment_purpose" {...register('payment_purpose')} />
          </div>

          <Button type="submit" className="w-full">
            Continue
          </Button>
        </form>
      </CardContent>
    </Card>
  )
}
