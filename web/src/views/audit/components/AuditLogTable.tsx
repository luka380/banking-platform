import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatDateTime, formatLabel } from '@/lib/utils/format'
import type { AuditChangelogEntry } from '@/types/audit'

/** The server quotes a text value: '"+381601112223"'. */
const toText = (value: string) => value.replace(/^"(.*)"$/, '$1') || '—'

interface AuditLogTableProps {
  entries: AuditChangelogEntry[]
}

export function AuditLogTable({ entries }: AuditLogTableProps) {
  if (entries.length === 0) {
    return <p className="text-sm text-muted-foreground">No audit entries.</p>
  }
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead className="w-16">ID</TableHead>
          <TableHead>Entity</TableHead>
          <TableHead>Action</TableHead>
          <TableHead>Field</TableHead>
          <TableHead>Old value</TableHead>
          <TableHead>New value</TableHead>
          <TableHead className="text-right">Changed by</TableHead>
          <TableHead>When</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {entries.map((e) => (
          <TableRow key={e.id}>
            <TableCell className="font-mono text-xs">{e.id}</TableCell>
            <TableCell>
              <span className="font-medium">{formatLabel(e.entity_type)}</span>
              <span className="text-muted-foreground"> {e.entity_id}</span>
            </TableCell>
            <TableCell>{formatLabel(e.action)}</TableCell>
            <TableCell>{formatLabel(e.field_name)}</TableCell>
            <TableCell
              className="max-w-[14ch] truncate font-mono text-xs"
              title={toText(e.old_value)}
            >
              {toText(e.old_value)}
            </TableCell>
            <TableCell
              className="max-w-[14ch] truncate font-mono text-xs"
              title={toText(e.new_value)}
            >
              {toText(e.new_value)}
            </TableCell>
            <TableCell className="text-right">Employee {e.actor_id}</TableCell>
            <TableCell>{formatDateTime(e.timestamp)}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
