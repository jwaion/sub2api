export const KEY_EXPIRATION_DAYS = ['7', '30', '90'] as const

interface KeyExpirationForm {
  enable_expiration: boolean
  expiration_preset: typeof KEY_EXPIRATION_DAYS[number] | 'custom'
  expiration_date: string
}

export function formatKeyExpiration(isoDate: string): string {
  const date = new Date(isoDate)
  const pad = (n: number) => n.toString().padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}

export function setKeyExpirationDays(form: KeyExpirationForm, days: typeof KEY_EXPIRATION_DAYS[number]) {
  form.expiration_preset = days
  const date = new Date()
  date.setDate(date.getDate() + Number(days))
  form.expiration_date = formatKeyExpiration(date.toISOString())
}

export function toggleKeyExpiration(form: KeyExpirationForm, editing = false) {
  form.enable_expiration = !form.enable_expiration
  if (!editing && form.enable_expiration && form.expiration_preset !== 'custom') {
    setKeyExpirationDays(form, form.expiration_preset)
  }
}

// The create endpoint takes whole days. Editing uses an absolute timestamp instead.
export function newKeyExpirationDays(form: KeyExpirationForm): number | undefined {
  const remaining = new Date(form.expiration_date).getTime() - Date.now()
  if (!Number.isFinite(remaining) || remaining <= 0) return undefined
  // A DST transition must not change the number of days in a preset.
  return form.expiration_preset === 'custom' ? Math.ceil(remaining / 86_400_000) : Number(form.expiration_preset)
}
