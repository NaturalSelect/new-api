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
import { Download, Expand, Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { downloadImage } from '../lib/media-utils'
import type { GeneratedImageItem } from '../types'
import type { LightboxImage } from './image-lightbox'

interface MessageImageGalleryProps {
  images: GeneratedImageItem[]
  onPreview: (img: LightboxImage) => void
  onRemix?: (url: string) => void
}

export function MessageImageGallery({
  images,
  onPreview,
  onRemix,
}: MessageImageGalleryProps) {
  const { t } = useTranslation()

  if (!images || images.length === 0) {
    return null
  }

  return (
    <div
      className={cn(
        'my-2 grid gap-3',
        images.length === 1
          ? 'max-w-lg grid-cols-1'
          : 'max-w-2xl grid-cols-1 sm:grid-cols-2'
      )}
    >
      {images.map((img, idx) => (
        <div
          key={img.id}
          className='group border-border/60 bg-muted/20 relative overflow-hidden rounded-2xl border'
        >
          <button
            type='button'
            onClick={() =>
              onPreview({
                url: img.url,
                alt: `${t('Generated image')} #${idx + 1}`,
                revisedPrompt: img.revisedPrompt,
              })
            }
            className='block w-full cursor-zoom-in overflow-hidden'
          >
            <img
              src={img.url}
              alt={img.revisedPrompt || `${t('Generated image')} ${idx + 1}`}
              loading='lazy'
              className='max-h-[460px] w-full object-contain transition-transform duration-200 group-hover:scale-[1.01]'
            />
          </button>

          <div className='absolute right-2 bottom-2 flex items-center gap-1 rounded-full bg-black/60 p-1 opacity-0 backdrop-blur-sm transition-opacity group-hover:opacity-100 max-md:opacity-100'>
            <Button
              type='button'
              variant='ghost'
              size='icon-xs'
              onClick={() =>
                onPreview({
                  url: img.url,
                  alt: `${t('Generated image')} #${idx + 1}`,
                  revisedPrompt: img.revisedPrompt,
                })
              }
              title={t('Zoom')}
              aria-label={t('Zoom')}
              className='size-7 rounded-full text-white hover:bg-white/20 hover:text-white'
            >
              <Expand className='size-3.5' />
            </Button>
            {onRemix && (
              <Button
                type='button'
                variant='ghost'
                size='icon-xs'
                onClick={() => onRemix(img.url)}
                title={t('Edit / Remix')}
                aria-label={t('Edit / Remix')}
                className='size-7 rounded-full text-white hover:bg-white/20 hover:text-white'
              >
                <Sparkles className='size-3.5' />
              </Button>
            )}
            <Button
              type='button'
              variant='ghost'
              size='icon-xs'
              onClick={() => downloadImage(img.url)}
              title={t('Download')}
              aria-label={t('Download')}
              className='size-7 rounded-full text-white hover:bg-white/20 hover:text-white'
            >
              <Download className='size-3.5' />
            </Button>
          </div>
        </div>
      ))}
    </div>
  )
}
