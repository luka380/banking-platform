import { useState } from 'react'
import { useLimitTemplates, useCreateLimitTemplate } from '@/hooks/useLimits'
import { AmountField } from '@/components/shared/AmountField'
import { formatRsd } from '@/lib/utils/format'
import { amountError, amountSchema } from '@/lib/utils/validation'
import type { CreateLimitTemplatePayload } from '@/types/limits'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@/components/ui/dialog'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import { LoadingSpinner } from '@/components/shared/LoadingSpinner'

interface LimitTemplatesDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

const TEMPLATE_LIMIT_FIELDS = [
  { key: 'max_loan_approval_amount', label: 'Highest Loan to Approve (RSD)' },
  { key: 'max_single_transaction', label: 'Highest Single Transaction (RSD)' },
  { key: 'max_daily_transaction', label: 'Highest Daily Total (RSD)' },
  { key: 'max_client_daily_limit', label: 'Highest Daily Limit of a Client (RSD)' },
  { key: 'max_client_monthly_limit', label: 'Highest Monthly Limit of a Client (RSD)' },
] as const

const EMPTY_TEMPLATE: CreateLimitTemplatePayload = {
  name: '',
  description: '',
  max_loan_approval_amount: '',
  max_single_transaction: '',
  max_daily_transaction: '',
  max_client_daily_limit: '',
  max_client_monthly_limit: '',
}

function LimitTemplatesInner({ onOpenChange }: LimitTemplatesDialogProps) {
  const { data, isLoading } = useLimitTemplates()
  const createMutation = useCreateLimitTemplate()
  const [showCreate, setShowCreate] = useState(false)
  const [form, setForm] = useState<CreateLimitTemplatePayload>(EMPTY_TEMPLATE)

  const templates = data?.templates ?? []

  const isValid =
    form.name.trim() !== '' &&
    TEMPLATE_LIMIT_FIELDS.every(({ key }) => amountError(form[key], amountSchema) === null)

  function handleFieldChange(key: string, value: string) {
    setForm((prev) => ({ ...prev, [key]: value }))
  }

  function handleCreate() {
    if (!isValid) return
    createMutation.mutate(form, {
      onSuccess: () => {
        setShowCreate(false)
        setForm(EMPTY_TEMPLATE)
      },
    })
  }

  if (isLoading) {
    return (
      <>
        <DialogHeader>
          <DialogTitle>Limit Templates</DialogTitle>
        </DialogHeader>
        <LoadingSpinner />
      </>
    )
  }

  if (showCreate) {
    return (
      <>
        <DialogHeader>
          <DialogTitle>Create Template</DialogTitle>
        </DialogHeader>
        <div className="flex flex-col gap-4 py-2">
          <div className="flex flex-col gap-2">
            <Label htmlFor="template-name">Name *</Label>
            <Input
              id="template-name"
              value={form.name}
              onChange={(e) => handleFieldChange('name', e.target.value)}
              placeholder="Template name"
            />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="template-description">Description</Label>
            <Input
              id="template-description"
              value={form.description}
              onChange={(e) => handleFieldChange('description', e.target.value)}
              placeholder="Template description"
            />
          </div>
          {TEMPLATE_LIMIT_FIELDS.map(({ key, label }) => (
            <AmountField
              key={key}
              id={`template-${key}`}
              label={label}
              value={form[key]}
              onChange={(value) => handleFieldChange(key, value)}
            />
          ))}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => setShowCreate(false)}>
            Back
          </Button>
          <Button onClick={handleCreate} disabled={!isValid || createMutation.isPending}>
            {createMutation.isPending ? 'Creating...' : 'Create'}
          </Button>
        </DialogFooter>
      </>
    )
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>Limit Templates</DialogTitle>
      </DialogHeader>
      {templates.length > 0 ? (
        <div className="max-h-[60vh] overflow-y-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>Description</TableHead>
                <TableHead>Loan to Approve</TableHead>
                <TableHead>Single Transaction</TableHead>
                <TableHead>Daily Total</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {templates.map((t) => (
                <TableRow key={t.id}>
                  <TableCell className="font-medium">{t.name}</TableCell>
                  <TableCell>{t.description}</TableCell>
                  <TableCell>{formatRsd(t.max_loan_approval_amount)}</TableCell>
                  <TableCell>{formatRsd(t.max_single_transaction)}</TableCell>
                  <TableCell>{formatRsd(t.max_daily_transaction)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      ) : (
        <p className="text-sm text-muted-foreground py-4">No templates yet.</p>
      )}
      <DialogFooter>
        <Button variant="outline" onClick={() => onOpenChange(false)}>
          Close
        </Button>
        <Button onClick={() => setShowCreate(true)}>Create Template</Button>
      </DialogFooter>
    </>
  )
}

export function LimitTemplatesDialog({ open, onOpenChange }: LimitTemplatesDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        {open && <LimitTemplatesInner open={open} onOpenChange={onOpenChange} />}
      </DialogContent>
    </Dialog>
  )
}
