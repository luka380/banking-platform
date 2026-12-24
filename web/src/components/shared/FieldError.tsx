/** The message under a field that is not filled in correctly. */
export function FieldError({ message }: { message: string | null | undefined }) {
  return message ? (
    <p role="alert" className="text-sm text-destructive mt-1">
      {message}
    </p>
  ) : null
}
