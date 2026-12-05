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
import { useEffect, useRef, useState } from 'react'
import { Camera } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { captureVideoFrameToAttachment } from '../lib/media-utils'
import type { PlaygroundAttachment } from '../types'

interface CameraCaptureDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  onCapture: (attachment: PlaygroundAttachment) => void
}

export function CameraCaptureDialog({
  open,
  onOpenChange,
  onCapture,
}: CameraCaptureDialogProps) {
  const { t } = useTranslation()
  const videoRef = useRef<HTMLVideoElement>(null)
  const streamRef = useRef<MediaStream | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [ready, setReady] = useState(false)

  useEffect(() => {
    if (!open) return
    let cancelled = false

    const startCamera = async () => {
      setError(null)
      setReady(false)
      try {
        if (!navigator.mediaDevices?.getUserMedia) {
          throw new Error(t('Camera is not supported in this browser'))
        }
        const stream = await navigator.mediaDevices.getUserMedia({
          video: { facingMode: 'environment' },
          audio: false,
        })
        if (cancelled) {
          stream.getTracks().forEach((track) => track.stop())
          return
        }
        streamRef.current = stream
        if (videoRef.current) {
          videoRef.current.srcObject = stream
          await videoRef.current.play()
          setReady(true)
        }
      } catch (err: unknown) {
        if (!cancelled) {
          setError(
            err instanceof Error ? err.message : t('Unable to access camera')
          )
        }
      }
    }

    startCamera()

    return () => {
      cancelled = true
      streamRef.current?.getTracks().forEach((track) => track.stop())
      streamRef.current = null
    }
  }, [open, t])

  const handleSnap = () => {
    if (!videoRef.current || !ready) return
    try {
      const attachment = captureVideoFrameToAttachment(
        videoRef.current,
        `camera-${Date.now()}.jpg`
      )
      onCapture(attachment)
      onOpenChange(false)
    } catch (err: unknown) {
      setError(
        err instanceof Error ? err.message : t('Failed to capture photo')
      )
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='sm:max-w-lg'>
        <DialogHeader>
          <DialogTitle>{t('Take a Photo')}</DialogTitle>
          <DialogDescription>
            {t('Capture an image from your camera to attach to the prompt.')}
          </DialogDescription>
        </DialogHeader>

        <div className='bg-muted relative aspect-video w-full overflow-hidden rounded-lg'>
          {error ? (
            <div className='text-destructive flex size-full items-center justify-center p-4 text-center text-xs'>
              {error}
            </div>
          ) : (
            <video
              ref={videoRef}
              playsInline
              muted
              className='size-full object-cover'
            />
          )}
        </div>

        <DialogFooter>
          <Button
            type='button'
            variant='outline'
            onClick={() => onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            disabled={!ready || Boolean(error)}
            onClick={handleSnap}
            className='gap-1.5'
          >
            <Camera className='size-4' />
            <span>{t('Capture')}</span>
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
