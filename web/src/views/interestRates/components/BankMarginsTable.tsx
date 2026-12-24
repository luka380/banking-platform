import { formatDate, formatLabel, formatPercent } from '@/lib/utils/format'
import type { BankMargin } from '@/types/bankMargins'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

interface BankMarginsTableProps {
  margins: BankMargin[]
  onEdit: (margin: BankMargin) => void
}

export function BankMarginsTable({ margins, onEdit }: BankMarginsTableProps) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Loan Type</TableHead>
          <TableHead>Margin</TableHead>
          <TableHead>Active</TableHead>
          <TableHead>Last Updated</TableHead>
          <TableHead>Actions</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {margins.map((margin) => (
          <TableRow key={margin.id}>
            <TableCell className="font-medium">{formatLabel(margin.loan_type)}</TableCell>
            <TableCell>{formatPercent(margin.margin)}</TableCell>
            <TableCell>
              <Badge variant={margin.active ? 'default' : 'secondary'}>
                {margin.active ? 'Active' : 'Inactive'}
              </Badge>
            </TableCell>
            <TableCell>{formatDate(margin.updated_at)}</TableCell>
            <TableCell>
              <Button variant="outline" size="sm" onClick={() => onEdit(margin)}>
                Edit
              </Button>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
