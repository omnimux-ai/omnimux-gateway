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
  selectedUrls?: string[]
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
  furniture: 'Furniture templates',
  animal: 'Animal templates',
}

export function ReferenceTemplatePickerDialog(
  props: ReferenceTemplatePickerDialogProps
) {
  const { t } = useTranslation()

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={props.title ?? t(SLOT_DIALOG_TITLES[props.slot])}
      contentClassName='sm:max-w-4xl'
    >
      <ReferenceTemplateBrowser
        slot={props.slot}
        selectedUrl={props.selectedUrl}
        selectedUrls={props.selectedUrls}
        defaultVariant={props.defaultVariant}
        onSelect={(selection) => {
          props.onSelect(selection)
          props.onOpenChange(false)
        }}
      />
    </Dialog>
  )
}
