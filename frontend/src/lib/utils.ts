import type { ClassValue } from 'clsx'
import { clsx } from 'clsx'
import { twMerge } from 'tailwind-merge'

// cn joins class names, the later winning where Tailwind utilities clash.
export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}
