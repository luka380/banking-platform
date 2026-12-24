import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Badge } from '@/components/ui/badge'
import { formatDate, formatLabel, formatRsd } from '@/lib/utils/format'
import type { TaxRecord } from '@/views/tax/types'
import { hoverLift, rowEnter } from '@/views/shared'

const USER_TYPE_LABEL: Record<string, string> = {
  client: 'Client',
  actuary: 'Actuary',
}

interface TaxTableProps {
  records: TaxRecord[]
}

export function TaxTable({ records }: TaxTableProps) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Name</TableHead>
          <TableHead>Type</TableHead>
          <TableHead className="text-right">Total Debt</TableHead>
          <TableHead>Last Collection</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {records.map((record) => (
          <TableRow
            key={`${record.user_type}-${record.user_id}`}
            className={`${hoverLift} ${rowEnter}`}
          >
            <TableCell className="font-medium">
              {[record.first_name, record.last_name].filter(Boolean).join(' ') ||
                `${formatLabel(record.user_type)} ${record.user_id}`}
            </TableCell>
            <TableCell>
              <Badge variant={record.user_type === 'actuary' ? 'default' : 'secondary'}>
                {USER_TYPE_LABEL[record.user_type] ?? record.user_type}
              </Badge>
            </TableCell>
            <TableCell className="text-right font-mono">
              {formatRsd(record.total_debt_rsd)}
            </TableCell>
            <TableCell>{formatDate(record.last_collection)}</TableCell>
          </TableRow>
        ))}
        {records.length === 0 && (
          <TableRow>
            <TableCell colSpan={4} className="text-center text-muted-foreground">
              No tax records found.
            </TableCell>
          </TableRow>
        )}
      </TableBody>
    </Table>
  )
}
