import { toast as sonner } from 'vue-sonner'

// What an action tells when it is done or has failed; an error stays longer,
// with its details a line each.
export const toast = {
  success: (title: string) => sonner.success(title),
  error: (title: string, lines: string[] = []) =>
    sonner.error(title, {
      description: lines.join('\n') || undefined,
      duration: 8000,
      descriptionClass: 'whitespace-pre-line break-words',
    }),
}
