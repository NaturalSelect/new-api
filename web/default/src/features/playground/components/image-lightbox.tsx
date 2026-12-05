/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { Download, Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { downloadImage } from '../lib/media-utils'

export interface LightboxImage {
  url: string
  alt?: string
  revisedPrompt?: string
}

interface ImageLightboxProps {
  image: LightboxImage | null
  onClose: () => void
  onRemix?: (url: string) => void
}

export function ImageLightbox({
  image,
  onClose,
  onRemix,
}: ImageLightboxProps) {
  const { t } = useTranslation()

  return (
    <Dialog open={Boolean(image)} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className='bg-background/95 max-h-[92vh] max-w-[min(94vw,1000px)] gap-3 overflow-hidden p-4 backdrop-blur-md sm:max-w-[min(94vw,1000px)]'>
        <DialogHeader className='pr-8'>
          <DialogTitle className='truncate text-sm font-medium'>
            {image?.alt || t('Image Preview')}
          </DialogTitle>
          {image?.revisedPrompt && (
            <DialogDescription className='line-clamp-2 text-xs'>
              {image.revisedPrompt}
            </DialogDescription>
          )}
        </DialogHeader>

        {image && (
          <div className='bg-muted/30 flex max-h-[70vh] items-center justify-center overflow-auto rounded-lg p-2'>
            <img
              src={image.url}
              alt={image.alt || t('Generated image')}
              className='max-h-[66vh] max-w-full rounded-md object-contain'
            />
          </div>
        )}

        {image && (
          <div className='flex flex-wrap items-center justify-end gap-2'>
            {onRemix && (
              <Button
                variant='secondary'
                size='sm'
                onClick={() => {
                  onRemix(image.url)
                  onClose()
                }}
                className='gap-1.5 rounded-full'
              >
                <Sparkles className='size-3.5' />
                <span>{t('Edit / Remix')}</span>
              </Button>
            )}
            <Button
              variant='default'
              size='sm'
              onClick={() => downloadImage(image.url)}
              className='gap-1.5 rounded-full'
            >
              <Download className='size-3.5' />
              <span>{t('Download')}</span>
            </Button>
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
