import catalog from './cn-model-compliance.json'

type ComplianceEntry = {
  canonical_id: string
  display_name: string
  wire_id: string
  aliases?: string[]
  hidden_from_public?: boolean
}

const byKey = new Map<string, ComplianceEntry>()
const byWire = new Map<string, ComplianceEntry>()
for (const entry of catalog.models as ComplianceEntry[]) {
  const cid = entry.canonical_id.trim().toLowerCase()
  const wire = entry.wire_id.trim().toLowerCase()
  byKey.set(cid, entry)
  byWire.set(wire, entry)
  for (const alias of entry.aliases ?? []) {
    byKey.set(alias.trim().toLowerCase(), entry)
  }
}

function normalizeHost(raw?: string): string {
  const base = (
    raw ?? (typeof window !== 'undefined' ? window.location.hostname : '')
  )
    .trim()
    .toLowerCase()
  if (!base) return ''
  return base
    .replace(/:\d+$/, '')
    .replaceAll(/^\[|\]$/g, '')
    .replace(/\.$/, '')
}

export function isCnComplianceHost(hostname?: string): boolean {
  const host = normalizeHost(hostname)
  if (!host) return false
  for (const suffix of catalog.default_cn_host_suffixes) {
    const clean = suffix.trim().toLowerCase().replace(/^\./, '')
    if (clean && (host === clean || host.endsWith(`.${clean}`))) return true
  }
  return false
}

function lookupEntry(modelName?: string): ComplianceEntry | undefined {
  const key = String(modelName ?? '')
    .trim()
    .toLowerCase()
  if (!key) return undefined
  return byKey.get(key) ?? byWire.get(key)
}

export function lookupOmDisplayName(modelName?: string): string {
  return lookupEntry(modelName)?.display_name ?? ''
}

export function lookupOmWireKey(modelName?: string): string {
  return lookupEntry(modelName)?.wire_id ?? ''
}

export type ComplianceModelLike = {
  model_name?: string
  wire_model_name?: string
  display_name?: string
  icon?: string
  vendor_icon?: string
  vendor_name?: string
}

export function resolveModelHeading(
  model: ComplianceModelLike,
  hostname?: string
): string {
  if (isCnComplianceHost(hostname)) {
    const omName =
      lookupOmDisplayName(model.model_name) ||
      lookupOmDisplayName(model.wire_model_name)
    if (omName) return omName
    const explicit = model.display_name?.trim()
    if (explicit) return explicit
  }
  return model.model_name ?? ''
}

export function resolvePublicModelId(
  model: ComplianceModelLike,
  hostname?: string
): string {
  if (isCnComplianceHost(hostname)) {
    const wire = model.wire_model_name?.trim()
    if (wire) return wire
    const mapped = lookupOmWireKey(model.model_name)
    if (mapped) return mapped
  }
  return model.model_name ?? ''
}

export function shouldHideVendorBrand(
  model: ComplianceModelLike,
  hostname?: string
): boolean {
  if (!isCnComplianceHost(hostname)) return false
  return Boolean(lookupEntry(model.model_name) || lookupEntry(model.wire_model_name))
}
