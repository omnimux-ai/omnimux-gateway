import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'

import type { ReferenceTemplateSelection, ReferenceTemplateSlot } from '../types'
import { ReferenceTemplateBrowser } from './reference-template-browser'

interface ReferenceTemplatePickerDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  slot: ReferenceTemplateSlot
  title?: string
  selectedUrl?: string
  defaultVariant?: string
  onSelect: (selection: ReferenceTemplateSelection) => void
}

const SLOT_DIALOG_TITLES: Record<ReferenceTemplateSlot, string> = {
  pose: 'Pose templates',
  costume: 'Outfit templates',
  portrait: 'Sample portraits',
  scene: 'Scene templates',
  style: 'Style templates',
  accessory: 'Accessory templates',
}

export function ReferenceTemplatePickerDialog({
  open,
  onOpenChange,
  slot,
  title,
  selectedUrl,
  defaultVariant,
  onSelect,
}: ReferenceTemplatePickerDialogProps) {
  const { t } = useTranslation()

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={title ?? t(SLOT_DIALOG_TITLES[slot])}
      contentClassName='sm:max-w-3xl'
    >
      <ReferenceTemplateBrowser
        slot={slot}
        selectedUrl={selectedUrl}
        defaultVariant={defaultVariant}
        onSelect={(selection) => {
          onSelect(selection)
          onOpenChange(false)
        }}
      />
    </Dialog>
  )
}
