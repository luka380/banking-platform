import { useForm, Controller } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { createTransferSchema } from '@/lib/utils/validation'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { AccountSelect } from '@/components/shared/AccountSelect'
import { AmountInput } from '@/components/shared/AmountInput'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import type { Account } from '@/types/account'
import type { z } from 'zod'

type FormValues = z.infer<typeof createTransferSchema>

interface CreateTransferFormProps {
  accounts: Account[]
  onSubmit: (data: FormValues) => void
}

export function CreateTransferForm({ accounts, onSubmit }: CreateTransferFormProps) {
  const {
    register,
    handleSubmit,
    control,
    formState: { errors },
  } = useForm<FormValues>({
    resolver: zodResolver(createTransferSchema),
  })

  return (
    <Card>
      <CardHeader>
        <CardTitle>Create Transfer</CardTitle>
      </CardHeader>
      <CardContent>
        <form onSubmit={handleSubmit(onSubmit)} className="space-y-4">
          <div>
            <Label htmlFor="from_account_number">Source Account</Label>
            <Controller
              name="from_account_number"
              control={control}
              render={({ field }) => (
                <AccountSelect
                  id="from_account_number"
                  label="Source Account"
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
            <Label htmlFor="to_account_number">Destination Account</Label>
            <Controller
              name="to_account_number"
              control={control}
              render={({ field }) => (
                <AccountSelect
                  id="to_account_number"
                  label="Destination Account"
                  accounts={accounts}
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

          <Button type="submit" className="w-full">
            Make Transfer
          </Button>
        </form>
      </CardContent>
    </Card>
  )
}
