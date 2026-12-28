import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { cn } from '@/lib/utils'

import {
  useReferenceTemplateCatalog,
  useReferenceTemplateShuffleSeed,
} from '../hooks/use-reference-templates'
import type {
  ReferenceTemplateSelection,
  ReferenceTemplateSlot,
} from '../types'
import { ReferenceTemplateBrowser } from './reference-template-browser'

interface ReferenceTemplatePickerDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  slot: ReferenceTemplateSlot
  slots?: readonly ReferenceTemplateSlot[]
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
  lighting: 'Lighting templates',
  hair: 'Hairstyle templates',
  accessory: 'Accessory templates',
  furniture: 'Furniture templates',
  animal: 'Animal templates',
}

const SLOT_TAB_LABELS: Record<ReferenceTemplateSlot, string> = {
  pose: 'Pose',
  costume: 'Outfit',
  portrait: 'Portrait',
  scene: 'Scene',
  style: 'Visual style',
  lighting: 'Lighting',
  hair: 'Hairstyle',
  accessory: 'Accessories',
  furniture: 'Furniture',
  animal: 'Animals',
}

export function ReferenceTemplatePickerDialog(
  props: ReferenceTemplatePickerDialogProps
) {
  const { t } = useTranslation()
  const shuffleSeed = useReferenceTemplateShuffleSeed(props.open)
  const [activeSlot, setActiveSlot] = useState<ReferenceTemplateSlot>(
    props.slot
  )
  const [prevOpen, setPrevOpen] = useState(props.open)
  const [prevSlot, setPrevSlot] = useState(props.slot)

  if (props.open !== prevOpen || props.slot !== prevSlot) {
    setPrevOpen(props.open)
    setPrevSlot(props.slot)
    if (props.open) {
      setActiveSlot(props.slot)
    }
  }

  const multiSlot = Boolean(props.slots && props.slots.length > 1)
  const slotList = props.slots ?? []
  const effectiveSlot =
    multiSlot && slotList.includes(activeSlot) ? activeSlot : props.slot
  const { data: catalog } = useReferenceTemplateCatalog(props.open && multiSlot)

  let dialogTitle = t(SLOT_DIALOG_TITLES[effectiveSlot])
  if (props.title) {
    dialogTitle = props.title
  } else if (multiSlot) {
    dialogTitle = t('Reference templates')
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={dialogTitle}
      contentClassName='sm:max-w-4xl [&>[data-slot=dialog-close]]:size-11'
    >
      <div className='flex flex-col gap-3'>
        {multiSlot ? (
          <div
            role='radiogroup'
            aria-label={t('Category')}
            className='flex flex-wrap items-center gap-1.5'
          >
            {slotList.map((slot) => {
              const active = effectiveSlot === slot
              const count = catalog?.slot_counts[slot]
              return (
                <button
                  key={slot}
                  type='button'
                  role='radio'
                  aria-checked={active}
                  onClick={() => setActiveSlot(slot)}
                  className={cn(
                    'inline-flex min-h-11 items-center gap-1 rounded-full border px-2.5 py-1 text-xs font-medium transition-colors md:min-h-6',
                    active
                      ? 'border-primary bg-primary/15 text-foreground'
                      : 'border-border/70 text-muted-foreground hover:text-foreground'
                  )}
                >
                  <span>{t(SLOT_TAB_LABELS[slot])}</span>
                  {typeof count === 'number' && count > 0 ? (
                    <span className='tabular-nums'>{count}</span>
                  ) : null}
                </button>
              )
            })}
          </div>
        ) : null}

        <ReferenceTemplateBrowser
          slot={effectiveSlot}
          shuffleSeed={shuffleSeed}
          selectedUrl={props.selectedUrl}
          selectedUrls={props.selectedUrls}
          defaultVariant={props.defaultVariant}
          onSelect={(selection) => {
            props.onSelect(selection)
            props.onOpenChange(false)
          }}
        />
      </div>
    </Dialog>
  )
}
