import { Input } from '@/components/ui/input'

/** Text field for an amount of money. The value stays the text the user typed. */
export function AmountInput(props: React.ComponentProps<'input'>) {
  return <Input inputMode="decimal" autoComplete="off" placeholder="0.00" {...props} type="text" />
}
